package apitest

import (
	"regexp"
	"strings"
	"testing"
	"time"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/SSinghNet/music-central/internal/auth"
)

type operation struct {
	name, method, path string
	hasBody            bool
	input, output      protoreflect.MessageDescriptor
}

var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

func (o operation) at(id string) string { return pathParameter.ReplaceAllString(o.path, id) }

func (o operation) access() auth.Access {
	switch {
	case strings.HasPrefix(o.path, "/v1/admin/"):
		return auth.AdminOnly
	case strings.HasPrefix(o.path, "/v1/auth/"), o.method == "GET" && !strings.HasPrefix(o.path, "/v1/me"):
		return auth.Public
	default:
		return auth.SignedIn
	}
}

func (o operation) body() any {
	if o.hasBody {
		return object{}
	}
	return nil
}

func (a *API) invoke(op operation, token string) *status.Status {
	a.t.Helper()
	ctx := a.t.Context()
	if token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	return status.Convert(a.Conn.Invoke(ctx, op.name, dynamicpb.NewMessage(op.input), dynamicpb.NewMessage(op.output)))
}

func operations(t testing.TB) []operation {
	t.Helper()
	var all []operation
	for _, file := range []protoreflect.FileDescriptor{
		centralv1.File_music_central_v1_account_proto, centralv1.File_music_central_v1_catalog_proto,
		centralv1.File_music_central_v1_library_proto, centralv1.File_music_central_v1_admin_proto,
		centralv1.File_music_central_v1_spotify_proto, centralv1.File_music_central_v1_social_proto,
	} {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				rule := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule)
				op := operation{name: "/" + string(service.FullName()) + "/" + string(method.Name()), hasBody: rule.GetBody() != "", input: method.Input(), output: method.Output()}
				switch pattern := rule.GetPattern().(type) {
				case *annotations.HttpRule_Get:
					op.method, op.path = "GET", pattern.Get
				case *annotations.HttpRule_Post:
					op.method, op.path = "POST", pattern.Post
				case *annotations.HttpRule_Put:
					op.method, op.path = "PUT", pattern.Put
				case *annotations.HttpRule_Patch:
					op.method, op.path = "PATCH", pattern.Patch
				case *annotations.HttpRule_Delete:
					op.method, op.path = "DELETE", pattern.Delete
				default:
					t.Fatalf("%s has no HTTP route", op.name)
				}
				all = append(all, op)
			}
		}
	}
	return all
}

func TestEveryOperationChecksAccess(t *testing.T) {
	t.Parallel()
	api := Start(t, unreachableMetadata(t))
	signer, err := auth.NewSigner(Secret)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(user string, at time.Time) string {
		token, _, err := signer.Sign(api.Data.Users[user], uuid.New(), at)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	rejected := map[string]string{
		"no token": "", "garbage": "garbage",
		"expired token": sign("admin", time.Now().Add(-time.Hour)), "disabled user": sign("robin", time.Now()),
	}
	user, admin := sign("casey", time.Now()), sign("admin", time.Now())

	contract := auth.ContractAccess()
	all := operations(t)
	if len(all) != len(contract) {
		t.Fatalf("found %d operations, but the contract has %d", len(all), len(contract))
	}
	for _, op := range all {
		t.Run(op.method+" "+op.path, func(t *testing.T) {
			api := api.in(t)
			level := op.access()
			if level != contract[op.name] {
				t.Fatalf("access = %v, want %v", contract[op.name], level)
			}
			check := func(who, token string, want int) {
				t.Helper()
				resp := api.Call(op.method, op.at(absentID), token, op.body())
				switch {
				case want != 0 && resp.Status != want:
					t.Errorf("%s got %d, want %d: %s", who, resp.Status, want, resp.Raw)
				case want == 0 && op.path == "/v1/auth/refresh" && resp.Status == 401 && resp.Text("message") == "refresh token is not valid":
				case want == 0 && (resp.Status == 401 || resp.Status == 403 || resp.Status == 500):
					t.Errorf("%s got %d: %s", who, resp.Status, resp.Raw)
				}
				answer := api.invoke(op, token)
				switch code := runtime.HTTPStatusFromCode(answer.Code()); {
				case want != 0 && code != want:
					t.Errorf("%s got %v over gRPC, want %d", who, answer, want)
				case want == 0 && answer.Message() == "refresh token is not valid":
				case want == 0 && (code == 401 || code == 403 || code == 500):
					t.Errorf("%s got %v over gRPC", who, answer)
				}
			}
			for who, token := range rejected {
				if level == auth.Public {
					check(who, token, 0)
				} else {
					check(who, token, 401)
				}
			}
			if level == auth.AdminOnly {
				check("user", user, 403)
			} else {
				check("user", user, 0)
			}
			check("admin", admin, 0)
		})
	}
}

func TestEveryOperationRejectsMalformedInput(t *testing.T) {
	t.Parallel()
	api := Start(t, unreachableMetadata(t))
	admin := api.Login("admin")
	tooBig := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`
	for _, op := range operations(t) {
		t.Run(op.method+" "+op.path, func(t *testing.T) {
			api := api.in(t)
			if op.hasBody {
				for name, body := range map[string]string{
					"cut short": `{"id":`, "not JSON": `hello`, "a list": `[]`, "a string": `"x"`, "invalid UTF-8": "{\"name\":\"\xff\"}", "too big": tooBig,
				} {
					if resp := api.Call(op.method, op.at(absentID), admin, body); resp.Status != 400 || resp.Get("code") != float64(invalidArgument) {
						t.Errorf("body that is %s got %d: %.200s", name, resp.Status, resp.Raw)
					}
				}
			}
			if op.at("") == op.path || strings.Contains(op.path, "{username}") || api.Call(op.method, op.at(absentID), admin, op.body()).Status == 501 {
				return
			}
			for _, id := range []string{
				"1", "x", "%00", "%FF", "%F0%9F%8E%A7", "%25", "null", absentID + "0", strings.ReplaceAll(absentID, "-", ""), "%7B" + absentID + "%7D", "urn:uuid:" + absentID,
				strings.Repeat("9", 5000),
			} {
				if resp := api.Call(op.method, op.at(id), admin, op.body()); resp.Status != 400 {
					t.Errorf("ID %.60q got %d: %.200s", id, resp.Status, resp.Raw)
				}
			}
		})
	}
}

func TestFormsWithInvalidUTF8AreTheClientsFault(t *testing.T) {
	t.Parallel()
	api := Start(t, unreachableMetadata(t))
	admin, form := api.Login("admin"), api.sending("application/x-www-form-urlencoded")
	for _, op := range operations(t) {
		for _, text := range []string{"%ff", "\xff"} {
			var fields []string
			for i := range op.input.Fields().Len() {
				fields = append(fields, string(op.input.Fields().Get(i).Name())+"="+text)
			}
			for _, method := range []string{op.method, "POST"} {
				if resp := form.Call(method, op.at(absentID), admin, strings.Join(fields, "&")); resp.Status == 500 {
					t.Errorf("%s %s with a form got %d: %s", method, op.path, resp.Status, resp.Raw)
				}
			}
		}
	}
	for _, query := range []string{"q=blue", "q=%ff"} {
		form.Expect(405, "POST", "/v1/search", "", query)
	}
}

func TestWrongMethodsAreNotAllowed(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for _, test := range []struct{ method, path, allowed string }{
		{"POST", "/v1/tags", "GET"},
		{"DELETE", "/v1/releases", "GET"},
		{"GET", "/v1/auth/login", "POST"},
		{"POST", "/v1/lists/" + absentID, "GET, PATCH, DELETE"},
		{"POST", "/healthz", "GET"},
	} {
		resp := api.Expect(405, test.method, test.path, "", nil)
		equal(t, "methods for "+test.path, resp.Header.Get("Allow"), test.allowed)
		equal(t, "message for "+test.path, resp.Text("message"), "Method Not Allowed")
	}
	equal(t, "methods for an unknown path", api.Expect(404, "GET", "/v1/nothing-here", "", nil).Header.Get("Allow"), "")
}

func TestUnknownIDsAreNotFound(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	for _, test := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/v1/releases/" + absentID, nil},
		{"GET", "/v1/releases/" + absentID + "/reviews", nil},
		{"PUT", "/v1/releases/" + absentID + "/review", object{"score": 1}},
		{"DELETE", "/v1/releases/" + absentID + "/review", nil},
		{"GET", "/v1/reviews/" + absentID, nil},
		{"GET", "/v1/artists/" + absentID, nil},
		{"GET", "/v1/artists/" + absentID + "/releases", nil},
		{"PATCH", "/v1/admin/record-labels/" + absentID, object{"name": "New"}},
		{"GET", "/v1/tags/" + absentID, nil},
		{"GET", "/v1/tags/" + absentID + "/releases", nil},
		{"GET", "/v1/users/" + absentID, nil},
		{"GET", "/v1/usernames/" + absentID, nil},
		{"GET", "/v1/usernames/nobody", nil},
		{"GET", "/v1/users/" + absentID + "/reviews", nil},
		{"GET", "/v1/users/" + absentID + "/charts?year=2000", nil},
		{"GET", "/v1/users/" + absentID + "/chart-years", nil},
		{"GET", "/v1/users/" + absentID + "/lists", nil},
		{"GET", "/v1/me/lists?release_id=" + absentID, nil},
		{"GET", "/v1/lists/" + absentID, nil},
		{"PATCH", "/v1/lists/" + absentID, object{"name": "x"}},
		{"DELETE", "/v1/lists/" + absentID, nil},
		{"GET", "/v1/lists/" + absentID + "/items", nil},
		{"POST", "/v1/lists/" + absentID + "/items", object{"release_id": api.Release("blue")}},
		{"PATCH", "/v1/lists/" + absentID + "/items/" + absentID, object{"position": 1}},
		{"DELETE", "/v1/lists/" + absentID + "/items/" + absentID, nil},
		{"PATCH", "/v1/admin/users/" + absentID, object{"display_name": "x"}},
		{"GET", "/v1/admin/users/" + absentID, nil},
		{"DELETE", "/v1/admin/users/" + absentID + "/login-block", nil},
		{"PATCH", "/v1/admin/artists/" + absentID, object{"name": "x"}},
		{"DELETE", "/v1/admin/releases/" + absentID, nil},
		{"POST", "/v1/admin/pending/" + absentID + "/restore", object{}},
		{"DELETE", "/v1/me/sessions/" + absentID, nil},
		{"GET", "/v1/users/" + absentID + "/statistics", nil},
		{"DELETE", "/v1/admin/reviews/" + absentID, nil},
		{"GET", "/v1/nothing-here", nil},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			api.in(t).ExpectError(notFound, "", test.method, test.path, admin, test.body)
		})
	}
}

func TestImageEndpointsNeedStorage(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	api.Expect(501, "PUT", "/v1/me/picture", token, object{"upload_id": "x"})
	api.Expect(501, "DELETE", "/v1/me/picture", token, nil)
	api.Expect(501, "POST", "/v1/uploads", token, object{"content_type": "image/png", "size_bytes": 10})
}

func TestUppercaseIDsAreAccepted(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id := api.Release("blue")
	equal(t, "id", api.Expect(200, "GET", "/v1/releases/"+strings.ToUpper(id), "", nil).Text("release.id"), id)
}

func TestNonASCIIHeadersAreHarmless(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for _, header := range []string{"User-Agent", "Referer", "Cookie", "Accept-Language", "Authorization", "Grpc-Metadata-Name"} {
		for _, value := range []string{"Björk 🎧", "\xff"} {
			equal(t, "status with "+header, api.StatusWithHeader("/v1/tags", header, value), 200)
		}
	}
}
