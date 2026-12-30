package api

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	defaultPageSize = 25
	maxPageSize     = 100
	maxOffset       = 1_000_000

	foreignKeyViolation = "23503"
	uniqueViolation     = "23505"
)

func Invalid(field, format string, args ...any) error {
	problem := fmt.Sprintf(format, args...)
	st, err := status.New(codes.InvalidArgument, field+" "+problem).WithDetails(&errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{{Field: field, Description: problem}},
	})
	if err != nil {
		return status.Error(codes.InvalidArgument, field+" "+problem)
	}
	return st.Err()
}

func NotFound(what string) error {
	return status.Error(codes.NotFound, what+" not found")
}

func OrNotFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return NotFound(what)
	}
	return err
}

func IsUniqueViolation(err error) bool     { return hasCode(err, uniqueViolation) }
func IsForeignKeyViolation(err error) bool { return hasCode(err, foreignKeyViolation) }

func hasCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func ParseID(field, raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return uuid.Nil, Invalid(field, "must be a UUID")
	}
	return id, nil
}

func Text(field, value string, shortest, longest int) (string, error) {
	value = strings.TrimSpace(value)
	if strings.ContainsRune(value, 0) {
		return "", Invalid(field, "must not contain null characters")
	}
	switch length := utf8.RuneCountInString(value); {
	case length == 0 && shortest > 0:
		return "", Invalid(field, "is required")
	case length < shortest:
		return "", Invalid(field, "must have at least %d characters", shortest)
	case length > longest:
		return "", Invalid(field, "must have at most %d characters", longest)
	}
	return value, nil
}

func IsWebURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func WebURLOrNone(raw string) string {
	if IsWebURL(raw) {
		return raw
	}
	return ""
}

type Page struct {
	Limit  int32
	Offset int32
}

type PageRequest interface {
	GetPageSize() int32
	GetPageToken() string
	GetPage() int32
}

func PageLimit(size int32) (int32, error) {
	if size < 0 {
		return 0, Invalid("page_size", "must not be negative")
	}
	return min(cmp.Or(size, defaultPageSize), maxPageSize), nil
}

func ParsePage(req PageRequest) (Page, error) {
	limit, err := PageLimit(req.GetPageSize())
	if err != nil {
		return Page{}, err
	}
	page := Page{Limit: limit}
	token, number := req.GetPageToken(), req.GetPage()
	switch {
	case number < 0:
		return Page{}, Invalid("page", "must not be negative")
	case number > 0 && token != "":
		return Page{}, Invalid("page", "must not be used with page_token")
	case number > maxOffset/limit+1:
		return Page{}, Invalid("page", "is too high")
	case number > 0:
		page.Offset = (number - 1) * limit
		return page, nil
	case token == "":
		return page, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return Page{}, Invalid("page_token", "is not valid")
	}
	offset, err := strconv.Atoi(string(raw))
	if err != nil || offset < 0 || offset > maxOffset {
		return Page{}, Invalid("page_token", "is not valid")
	}
	page.Offset = int32(offset)
	return page, nil
}

type Listing[T any] struct {
	Rows  []T
	Next  string
	Total int32
}

func List[T any](page Page, query func(limit, offset int32) ([]T, error), total func(T) int32) (Listing[T], error) {
	rows, err := query(page.Limit+1, page.Offset)
	if err != nil {
		return Listing[T]{}, err
	}
	counted := rows
	if len(rows) == 0 && page.Offset > 0 {
		if counted, err = query(1, 0); err != nil {
			return Listing[T]{}, err
		}
	}
	listing := Listing[T]{Rows: rows}
	if len(counted) > 0 {
		listing.Total = total(counted[0])
	}
	if len(rows) > int(page.Limit) {
		listing.Rows = rows[:page.Limit]
		if next := page.Offset + page.Limit; next <= maxOffset {
			listing.Next = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(int(next))))
		}
	}
	return listing, nil
}

type countedID struct {
	ID    uuid.UUID
	Total int32
}

func ListIDs[T ~struct {
	ID    uuid.UUID
	Total int32
}](page Page, query func(limit, offset int32) ([]T, error)) (Listing[uuid.UUID], error) {
	found, err := List(page, query, func(row T) int32 { return countedID(row).Total })
	ids := make([]uuid.UUID, len(found.Rows))
	for i, row := range found.Rows {
		ids[i] = countedID(row).ID
	}
	return Listing[uuid.UUID]{Rows: ids, Next: found.Next, Total: found.Total}, err
}

var statusPrefix = regexp.MustCompile(`rpc error: code = (\w+|Code\(\d+\)) desc = `)

func DateText(field string, d *date.Date) (*string, error) {
	if d == nil || (d.Year == 0 && d.Month == 0 && d.Day == 0) {
		return nil, nil
	}
	if d.Year < 1 || d.Year > 9999 || d.Month < 0 || d.Month > 12 || d.Day < 0 || (d.Day > 0 && d.Month == 0) {
		return nil, Invalid(field, "is not a valid date")
	}
	text := fmt.Sprintf("%04d", d.Year)
	if d.Month > 0 {
		text += fmt.Sprintf("-%02d", d.Month)
	}
	if d.Day > 0 {
		text += fmt.Sprintf("-%02d", d.Day)
		if _, err := time.Parse(time.DateOnly, text); err != nil {
			return nil, Invalid(field, "is not a valid date")
		}
	}
	return &text, nil
}

func Date(text string) *date.Date {
	if text == "" {
		return nil
	}
	var parts [3]int32
	for i, part := range strings.SplitN(text, "-", 3) {
		n, _ := strconv.ParseInt(part, 10, 32)
		parts[i] = int32(n)
	}
	return &date.Date{Year: parts[0], Month: parts[1], Day: parts[2]}
}

func MustExist(exists bool, err error, what string) error {
	if err == nil && !exists {
		return NotFound(what)
	}
	return err
}

func Duration(milliseconds *int64) *durationpb.Duration {
	if milliseconds == nil {
		return nil
	}
	return durationpb.New(time.Duration(*milliseconds) * time.Millisecond)
}

func ErrorText(err error) string {
	return Printable(statusPrefix.ReplaceAllString(err.Error(), ""))
}

func Printable(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "?")
}
