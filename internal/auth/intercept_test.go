package auth

import (
	"context"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv2/options"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestOnlyAnEmptySecurityRequirementMakesAMethodPublic(t *testing.T) {
	signIn := &options.SecurityRequirement{SecurityRequirement: map[string]*options.SecurityRequirement_SecurityRequirementValue{"bearer": {}}}
	for name, test := range map[string]struct {
		operation *options.Operation
		want      Access
	}{
		"no annotation":     {nil, SignedIn},
		"only deprecated":   {&options.Operation{Deprecated: true}, SignedIn},
		"only a summary":    {&options.Operation{Summary: "Lists things"}, SignedIn},
		"a sign-in scheme":  {&options.Operation{Security: []*options.SecurityRequirement{signIn}}, SignedIn},
		"an empty security": {&options.Operation{Security: []*options.SecurityRequirement{{}}, Deprecated: true}, Public},
	} {
		method := &descriptorpb.MethodOptions{}
		if test.operation != nil {
			proto.SetExtension(method, options.E_Openapiv2Operation, test.operation)
		}
		if got := methodAccess("CatalogService", method); got != test.want {
			t.Errorf("%s: access = %v, want %v", name, got, test.want)
		}
		if got := methodAccess("AdminService", method); got != AdminOnly {
			t.Errorf("%s: access in the admin service = %v", name, got)
		}
	}
}

func TestMethodsWithoutARuleAreRefused(t *testing.T) {
	const unlisted, reflection = "/music.central.v1.NewService/ListThings", "/grpc.reflection.v1.ServerReflection/ServerReflectionInfo"
	for method, want := range map[string]codes.Code{unlisted: codes.PermissionDenied, grpc_health_v1.Health_Check_FullMethodName: codes.OK, reflection: codes.OK} {
		_, err := Intercept(nil, nil)(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) { return nil, nil })
		if status.Code(err) != want {
			t.Errorf("%s: %v, want %v", method, err, want)
		}
		err = InterceptStream(nil, nil, &grpc.StreamServerInfo{FullMethod: method}, func(any, grpc.ServerStream) error { return nil })
		if status.Code(err) != want {
			t.Errorf("%s as a stream: %v, want %v", method, err, want)
		}
	}
}
