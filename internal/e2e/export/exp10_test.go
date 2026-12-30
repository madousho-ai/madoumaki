//go:build integration

package export_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// The credentials of the seaweedfs started by make s3 and CI.
const (
	s3AccessKey = "madoumaki"
	s3SecretKey = "madoumaki-secret"
	s3Region    = "us-east-1"
)

func s3Bucket(t *testing.T, endpoint string) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	bucket := "madoumaki-exp10-" + hex.EncodeToString(b)
	c := s3.New(s3.Options{Region: s3Region, BaseEndpoint: aws.String(endpoint), UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(s3AccessKey, s3SecretKey, "")})
	if _, err := c.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	return bucket
}

// noRedirect does not follow a 302, so the test sees the presigned link itself.
func noRedirect(c *testutil.Client) *http.Client {
	h := *c.HTTP
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &h
}

func rawGet(t *testing.T, h *http.Client, u string, header http.Header) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(req.Header, header)
	resp, err := h.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func linkTTL(t *testing.T, location string) string {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("X-Amz-Expires")
}

// EXP-10: an S3 export downloads through a 302 to a presigned link that unpacks; the link lives 300s,
// or only as long as the export has left. Runs only with MADOUMAKI_TEST_S3_ENDPOINT.
func TestEXP10_S3Download(t *testing.T) {
	endpoint := os.Getenv("MADOUMAKI_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("MADOUMAKI_TEST_S3_ENDPOINT is not set; run make s3")
	}
	t.Parallel()
	bucket := s3Bucket(t, endpoint)
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{Clock: clk, Configure: func(c *config.Config) {
		c.Exports.Backend = "s3"
		c.Exports.Backends = map[string]config.ExportBackend{"s3": {Type: "s3", Endpoint: endpoint, Region: s3Region,
			Bucket: bucket, Prefix: "exp10/", PathStyle: true, AccessKeyID: s3AccessKey, SecretAccessKey: s3SecretKey}}
	}}, testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	e.setSettings(t, settings{TTLDays: 1})
	e.recordAll(t)
	e.send(t, senderID, "上传到 S3", 1)
	ex := e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).ID(t)
	e.runBatch(t)
	dl := e.BaseURL + exportsPath(e.G.ID, strconv.FormatInt(ex, 10), "download")

	resp := rawGet(t, noRedirect(e.Owner), dl, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("download status = %d, want 302", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if got := linkTTL(t, loc); got != "300" {
		t.Errorf("link X-Amz-Expires = %q with a day left, want 300", got)
	}
	obj := rawGet(t, http.DefaultClient, loc, nil)
	body, err := io.ReadAll(obj.Body)
	obj.Body.Close()
	if err != nil || obj.StatusCode != http.StatusOK {
		t.Fatalf("GET presigned link: %d %v", obj.StatusCode, err)
	}
	p := unzip(t, body)
	if len(p.lines) != 1 || path(t, p.lines[0], "trace", "snapshot", "message", "text") != "上传到 S3" {
		t.Errorf("zip from S3 lines = %v, want the one record", p.lines)
	}

	var row store.RecordExport
	if err := e.DB.Take(&row, ex).Error; err != nil {
		t.Fatal(err)
	}
	// 500ms of slack so the second the request takes does not truncate 120 to 119.
	clk.Set(row.ExpiresAt.Add(-2*time.Minute - 500*time.Millisecond))
	resp = rawGet(t, noRedirect(e.Owner), dl, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("download with 2 minutes left: status %d, want 302", resp.StatusCode)
	}
	if got := linkTTL(t, resp.Header.Get("Location")); got != "120" {
		t.Errorf("link X-Amz-Expires = %q with 2 minutes left, want 120", got)
	}
}

// EXP-10: the local backend serves byte ranges and forbids caching.
func TestEXP10_LocalRange(t *testing.T) {
	t.Parallel()
	e := start(t, testutil.AppOptions{}, testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	e.setSettings(t, settings{})
	e.recordAll(t)
	e.send(t, senderID, "本地", 1)
	ex := e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).ID(t)
	e.runBatch(t)
	dl := e.BaseURL + exportsPath(e.G.ID, strconv.FormatInt(ex, 10), "download")
	whole := rawGet(t, e.Owner.HTTP, dl, nil)
	all, _ := io.ReadAll(whole.Body)
	whole.Body.Close()
	resp := rawGet(t, e.Owner.HTTP, dl, http.Header{"Range": {"bytes=0-9"}})
	part, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range download status = %d, want 206", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if want := "bytes 0-9/" + strconv.Itoa(len(all)); resp.Header.Get("Content-Range") != want {
		t.Errorf("Content-Range = %q, want %q", resp.Header.Get("Content-Range"), want)
	}
	if string(part) != string(all[:10]) {
		t.Errorf("range bytes = %q, want the first 10 bytes %q", part, all[:10])
	}
	if got := whole.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("full download Cache-Control = %q, want no-store", got)
	}
}
