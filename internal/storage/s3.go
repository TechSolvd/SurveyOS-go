package storage

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/logging"
)

type s3Store struct {
	sdk             *s3.Client
	http            *http.Client
	bucket, baseURL string
}

func openS3(c Config) (Store, error) {
	d, err := endpoint(c)
	if err != nil || !labelPattern.MatchString(c.Region) || strings.TrimSpace(c.AccessKey) == "" || strings.TrimSpace(c.SecretKey) == "" {
		return nil, errConfig
	}
	return newS3(c, d.client()), nil
}

func newS3(c Config, client *http.Client) *s3Store {
	base, _ := url.Parse(c.Endpoint) // previously validated
	if c.PathStyle {
		base.Path = "/" + c.Bucket + "/"
	} else {
		base.Host = c.Bucket + "." + base.Host
		base.Path = "/"
	}
	sdk := s3.New(s3.Options{
		Region: c.Region, BaseEndpoint: aws.String(c.Endpoint), UsePathStyle: c.PathStyle,
		HTTPClient: client, Credentials: credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, ""),
		RetryMaxAttempts: 1, Logger: logging.Nop{},
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &s3Store{sdk, client, c.Bucket, base.String()}
}

func (s *s3Store) Put(ctx context.Context, key string, data []byte) error {
	if !validKey(key) {
		return errStorage
	}
	// Retest bucket privacy before sending sensitive bytes in case policy drifted.
	if err := s.Probe(ctx); err != nil {
		return err
	}
	return s.put(ctx, key, data)
}

func (s *s3Store) put(ctx context.Context, key string, data []byte) error {
	_, err := s.sdk.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: &key, Body: bytes.NewReader(data),
		IfNoneMatch: aws.String("*"), CacheControl: aws.String("no-store"),
		ContentType: aws.String("application/octet-stream"),
	})
	if err != nil {
		return errStorage
	}
	return nil
}

func (s *s3Store) Get(ctx context.Context, key string, limit int64) ([]byte, error) {
	if !validKey(key) {
		return nil, errStorage
	}
	return s.get(ctx, key, limit)
}

func (s *s3Store) get(ctx context.Context, key string, limit int64) ([]byte, error) {
	response, err := s.sdk.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return nil, errStorage
	}
	return readBounded(response.Body, limit)
}

// Use the same guarded transport without credentials. Timeouts, redirects,
// unexpected statuses and protocol failures are not proof of privacy.
func (s *s3Store) anonymousDenied(ctx context.Context, suffix string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+suffix, nil)
	if err != nil {
		return false
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	default:
		return false
	}
}

func (s *s3Store) Probe(ctx context.Context) error {
	key, data := probeData()
	if err := s.put(ctx, key, data); err != nil {
		return err
	}
	got, err := s.get(ctx, key, int64(len(data)))
	if !s.anonymousDenied(ctx, key) || !s.anonymousDenied(ctx, "?list-type=2&max-keys=1") {
		err = errStorage
	}
	_, deleteErr := s.sdk.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	return checkProbe(got, data, err, deleteErr)
}
