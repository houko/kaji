//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// r2 keeps each build in a folder of its own, <prefix>/<upload id>/, in a Cloudflare R2 bucket.
type r2 struct {
	client         *s3.Client
	bucket, prefix string
}

func newR2(ctx context.Context, c protocol.RolloutR2Config) (*r2, error) {
	if c.Endpoint == "" || c.Bucket == "" {
		return nil, errors.New("the R2 bucket is not set up: set rollout.r2.endpoint and rollout.r2.bucket with `kaji daemon config set`")
	}
	// The credentials of a cloud machine are not for Cloudflare.
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion("auto"), awsconfig.WithEC2IMDSClientEnableState(imds.ClientDisabled))
	if err != nil {
		return nil, fmt.Errorf("read the R2 credentials: %w", err)
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		return nil, fmt.Errorf("no R2 credentials: set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY to an R2 API token, or AWS_PROFILE to a profile that has one: %w", err)
	}
	prefix := strings.Trim(c.Prefix, "/")
	if prefix == "" {
		prefix = targetName
	}
	return &r2{bucket: c.Bucket, prefix: prefix + "/", client: s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(c.Endpoint)
		o.UsePathStyle = true
		// R2 does not have all checksums that the SDK adds by itself. The signature covers the content.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})}, nil
}

func (t *r2) String() string { return "the R2 bucket " + t.bucket }

func (t *r2) keyFor(uploadID, platform string) *string {
	return aws.String(t.prefix + uploadID + "/" + fileName(platform))
}

func (t *r2) Upload(ctx context.Context, b Build) error {
	id := b.uploadID()
	for _, platform := range slices.Sorted(maps.Keys(b.Binaries)) {
		if err := t.put(ctx, b, id, platform); err != nil {
			return fmt.Errorf("%s: %w", fileName(platform), err)
		}
	}
	return nil
}

func (t *r2) put(ctx context.Context, b Build, uploadID, platform string) error {
	bin, key := b.Binaries[platform], t.keyFor(uploadID, platform)
	head, err := t.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &t.bucket, Key: key})
	if err == nil && aws.ToInt64(head.ContentLength) == bin.Size && head.Metadata["sha256"] == bin.SHA256 {
		return nil
	}
	if missing := (*types.NotFound)(nil); err != nil && !errors.As(err, &missing) {
		return err
	}
	f, err := os.Open(bin.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = t.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &t.bucket, Key: key, Body: f, ContentLength: aws.Int64(bin.Size), ContentType: aws.String("application/octet-stream"), Metadata: map[string]string{"sha256": bin.SHA256}})
	return err
}

func (t *r2) Link(ctx context.Context, b Build, platform string) (string, error) {
	id := b.uploadID()
	// Someone may have emptied the bucket since the upload.
	if err := t.put(ctx, b, id, platform); err != nil {
		return "", fmt.Errorf("upload to %s: %w", t, err)
	}
	req, err := s3.NewPresignClient(t.client).PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &t.bucket, Key: t.keyFor(id, platform)}, s3.WithPresignExpires(linkLifetime))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

func (t *r2) Prune(ctx context.Context, b Build) error {
	keys, at := map[string][]string{}, map[string]time.Time{}
	pages := s3.NewListObjectsV2Paginator(t.client, &s3.ListObjectsV2Input{Bucket: &t.bucket, Prefix: &t.prefix})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			key := aws.ToString(o.Key)
			id, _, _ := strings.Cut(strings.TrimPrefix(key, t.prefix), "/")
			if !isUploadID(id) {
				continue
			}
			keys[id] = append(keys[id], key)
			if m := aws.ToTime(o.LastModified); m.After(at[id]) {
				at[id] = m
			}
		}
	}
	all := make([]upload, 0, len(keys))
	for id := range keys {
		all = append(all, upload{id: id, at: at[id]})
	}
	for _, old := range outdated(all, b.uploadID()) {
		for _, key := range keys[old.id] {
			if _, err := t.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &t.bucket, Key: &key}); err != nil {
				return err
			}
		}
	}
	return nil
}
