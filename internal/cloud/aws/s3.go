package aws

import (
	"context"
	"errors"
	"os"
	"strings"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// Object is s3://bucket/key.
type Object struct {
	Bucket, Key string
}

// URI is s3://bucket/key.
func (o Object) URI() string { return "s3://" + o.Bucket + "/" + o.Key }

// ParseObject parses s3://bucket/key.
func ParseObject(uri string) (Object, bool) {
	rest, ok := strings.CutPrefix(uri, "s3://")
	if !ok {
		return Object{}, false
	}
	b, k, ok := strings.Cut(rest, "/")
	if !ok || b == "" || k == "" {
		return Object{}, false
	}
	return Object{b, k}, true
}

// S3 returns an S3 client.
func (s *Session) S3() *s3.Client { return s3.NewFromConfig(s.Config) }

// Upload uploads a file.
func (s *Session) Upload(ctx context.Context, path string, obj Object, contentType string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = s.S3().PutObject(ctx, &s3.PutObjectInput{Bucket: sdk.String(obj.Bucket), Key: sdk.String(obj.Key), Body: f, ContentType: sdk.String(contentType)})
	return err
}

// Delete deletes an object.
func (s *Session) Delete(ctx context.Context, obj Object) error {
	_, err := s.S3().DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: sdk.String(obj.Bucket), Key: sdk.String(obj.Key)})
	return err
}

// CheckBucket lists one object under wincappy/ (doctor).
func (s *Session) CheckBucket(ctx context.Context, bucket string) error {
	_, err := s.S3().ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: sdk.String(bucket), Prefix: sdk.String("wincappy/"), MaxKeys: sdk.Int32(1)})
	return err
}

// ErrorCode returns the AWS error code of an SDK error.
func ErrorCode(err error) (code, message string, ok bool) {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		return ae.ErrorCode(), ae.ErrorMessage(), true
	}
	return "", "", false
}
