package images

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const (
	publicPrefix = "images/"
	uploadPrefix = "uploads/"
	immutable    = "public, max-age=31536000, immutable"
	anyObject    = "*"
	callTimeout  = 20 * time.Second
)

var (
	ErrNoObject = errors.New("there is no such object")
	ErrTooLarge = fmt.Errorf("the image is over %d MB", MaxBytes>>20)
)

type Config struct {
	Bucket         string
	Region         string
	Endpoint       string
	UploadEndpoint string
	AccessKeyID    string
	SecretKey      string
	PublicURL      string
}

func (c Config) check() error {
	if c.Bucket == "" || c.AccessKeyID == "" || c.SecretKey == "" {
		return errors.New("S3_BUCKET, S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY must be set together")
	}
	for name, address := range map[string]string{"IMAGES_URL": c.PublicURL, "S3_ENDPOINT": c.Endpoint, "S3_UPLOAD_ENDPOINT": c.UploadEndpoint} {
		if address == "" && name != "IMAGES_URL" {
			continue
		}
		parsed, err := url.Parse(address)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("%s must be an http or https address", name)
		}
	}
	return nil
}

type Storage struct {
	bucket  string
	client  *s3.Client
	uploads *s3.PresignClient
}

func NewStorage(config Config) (*Storage, error) {
	if err := config.check(); err != nil {
		return nil, err
	}
	connect := func(endpoint string) *s3.Client {
		return s3.New(s3.Options{
			Region: cmp.Or(config.Region, "us-east-1"), Credentials: credentials.NewStaticCredentialsProvider(config.AccessKeyID, config.SecretKey, ""),
			HTTPClient: &http.Client{Timeout: callTimeout}, RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
			ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		}, func(options *s3.Options) {
			if endpoint != "" {
				options.BaseEndpoint, options.UsePathStyle = aws.String(endpoint), true
			}
		})
	}
	uploads := connect(cmp.Or(config.UploadEndpoint, config.Endpoint))
	return &Storage{bucket: config.Bucket, client: connect(config.Endpoint), uploads: s3.NewPresignClient(uploads)}, nil
}

func (s *Storage) put(ctx context.Context, key string, data []byte) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: &key, Body: bytes.NewReader(data), ContentLength: aws.Int64(int64(len(data))),
		ContentType: aws.String(storedType), CacheControl: aws.String(immutable),
	})
	return err
}

func (s *Storage) get(ctx context.Context, key string) ([]byte, error) {
	object, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if hasCode(err, "NoSuchKey", "NotFound") {
		return nil, ErrNoObject
	}
	if err != nil {
		return nil, err
	}
	defer object.Body.Close()
	return readLimited(object.Body, aws.ToInt64(object.ContentLength))
}

func (s *Storage) delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	if hasCode(err, "NoSuchKey", "NotFound") {
		return nil
	}
	return err
}

func (s *Storage) uploadURL(ctx context.Context, key, contentType string, size int64, lifetime time.Duration) (address string, headers map[string]string, err error) {
	request, err := s.uploads.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: &key, ContentType: &contentType, ContentLength: &size, IfNoneMatch: aws.String(anyObject),
	}, s3.WithPresignExpires(lifetime))
	if err != nil {
		return "", nil, err
	}
	return request.URL, map[string]string{"Content-Type": contentType, "If-None-Match": anyObject}, nil
}

func (s *Storage) SetUpBucket(ctx context.Context) error {
	if _, err := s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &s.bucket}); err != nil && !hasCode(err, "BucketAlreadyOwnedByYou", "BucketAlreadyExists") {
		return fmt.Errorf("create the bucket: %w", err)
	}
	policy, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{
		"Effect": "Allow", "Principal": "*", "Action": []string{"s3:GetObject"}, "Resource": []string{"arn:aws:s3:::" + s.bucket + "/" + publicPrefix + "*"},
	}}})
	if err != nil {
		return err
	}
	if _, err := s.client.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{Bucket: &s.bucket, Policy: aws.String(string(policy))}); err != nil {
		return fmt.Errorf("make images public: %w", err)
	}
	if _, err := s.client.PutBucketCors(ctx, &s3.PutBucketCorsInput{Bucket: &s.bucket, CORSConfiguration: &types.CORSConfiguration{
		CORSRules: []types.CORSRule{{AllowedOrigins: []string{"*"}, AllowedMethods: []string{"PUT", "GET"}, AllowedHeaders: []string{"*"}}},
	}}); err != nil {
		return fmt.Errorf("allow uploads from browsers: %w", err)
	}
	return nil
}

func hasCode(err error, codes ...string) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, code := range codes {
		if strings.EqualFold(apiErr.ErrorCode(), code) {
			return true
		}
	}
	return false
}

func readLimited(body io.Reader, expected int64) ([]byte, error) {
	var data bytes.Buffer
	data.Grow(int(min(max(expected, 0), MaxBytes)) + bytes.MinRead)
	_, err := data.ReadFrom(io.LimitReader(body, MaxBytes+1))
	if err == nil && data.Len() > MaxBytes {
		return nil, ErrTooLarge
	}
	return data.Bytes(), err
}
