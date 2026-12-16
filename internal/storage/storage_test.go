package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalPrivateExclusive(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SURVEYOS_STORAGE_ROOT", root)
	s, err := Open(Config{Kind: "local", Bucket: "records"})
	require.NoError(t, err)
	ctx := t.Context()
	require.NoError(t, s.Probe(ctx))
	dir := filepath.Join(root, "records")
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
	for _, key := range []string{"../oops", ".", "probe-secret", "/absolute", "a/b", ""} {
		require.Error(t, s.Put(ctx, key, []byte("data")))
		_, err = s.Get(ctx, key, 4)
		require.Error(t, err)
	}
	data := []byte("immutable")
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for range cap(results) {
		wg.Go(func() { results <- s.Put(ctx, "unique", data) })
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	fi, err := os.Stat(filepath.Join(dir, "unique"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), fi.Mode().Perm())
	require.Error(t, s.Put(ctx, "unique", []byte("changed")))
	_, err = s.Get(ctx, "unique", 8)
	require.Error(t, err)
	got, err := s.Get(ctx, "unique", 9)
	require.NoError(t, err)
	require.Equal(t, data, got)
	require.NoError(t, os.Symlink("unique", filepath.Join(dir, "alias")))
	_, err = s.Get(ctx, "alias", 9)
	require.Error(t, err)
	require.NoError(t, os.Chmod(dir, 0755))
	require.Error(t, s.Probe(ctx))
}

func testConfig() Config {
	return Config{Kind: "s3", Endpoint: "https://s3.example.com", Bucket: "records", AccessKey: "synthetic-id", SecretKey: "synthetic-secret", Region: "auto", PathStyle: true}
}

func TestConfiguration(t *testing.T) {
	t.Setenv("SURVEYOS_STORAGE_ROOT", "")
	t.Setenv("SURVEYOS_STORAGE_TRUSTED_HOSTS", "")
	_, err := Open(Config{Kind: "local", Bucket: "records"})
	require.Error(t, err)
	c := testConfig()
	wire, err := json.Marshal(c)
	require.NoError(t, err)
	require.NotContains(t, fmt.Sprintf("%+v %#v %s", c, c, wire), "synthetic")
	for _, endpoint := range []string{"http://s3.example.com", "https://user:secret@example.com", "https://s3.example.com/a", "https://example.com?secret", "https://example.com#frag", "https://localhost", "https://127.0.0.1", "https://[::1]", "https://169.254.169.254", "https://192.168.10.1", "https://example.com:0", "https://example.com:65536"} {
		c.Endpoint = endpoint
		_, err := Open(c)
		require.Error(t, err, endpoint)
	}
	t.Setenv("SURVEYOS_STORAGE_TRUSTED_HOSTS", "storage.internal,192.168.10.1")
	c.Endpoint = "https://192.168.10.1:9000"
	_, err = Open(c)
	require.NoError(t, err)
	c.Bucket = "../other"
	_, err = Open(c)
	require.Error(t, err)
}

func TestDNSPolicy(t *testing.T) {
	for _, s := range []string{"0.0.0.0", "127.0.0.2", "::ffff:127.0.0.1", "169.254.169.254", "100.100.100.200", "168.63.129.16", "fe80::1", "::1", "fd00:ec2::254", "64:ff9b::a9fe:a9fe", "2002:7f00:1::", "224.0.0.1"} {
		require.False(t, allowedIP(netip.MustParseAddr(s), true), s)
	}
	for _, s := range []string{"10.0.0.1", "::ffff:192.168.0.1", "fd00::1"} {
		ip := netip.MustParseAddr(s)
		require.False(t, allowedIP(ip, false))
		require.True(t, allowedIP(ip, true))
	}
	for _, s := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		require.True(t, allowedIP(netip.MustParseAddr(s), false))
	}
	d, err := endpoint(testConfig())
	require.NoError(t, err)
	calls := 0
	d.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.0.0.1")}, nil
	}
	for _, address := range []string{"other.example.com:443", "s3.example.com:443", "s3.example.com:443"} {
		_, err := d.dial(t.Context(), "tcp", address)
		require.ErrorIs(t, err, errStorage)
	}
	require.Equal(t, 2, calls)
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestS3ProbeAndUpload(t *testing.T) {
	for _, scenario := range []string{"path", "virtual", "public", "list", "corrupt", "redirect", "denied", "cleanup"} {
		t.Run(scenario, func(t *testing.T) {
			c := testConfig()
			host, prefix := "s3.example.com", "/records/"
			if scenario == "virtual" {
				c.PathStyle = false
				host, prefix = "records.s3.example.com", "/"
			}
			d, err := endpoint(c)
			require.NoError(t, err)
			require.Equal(t, host, d.host)
			client := d.client()
			objects := map[string]string{}
			client.Transport = transport(func(req *http.Request) (*http.Response, error) {
				require.Equal(t, host, req.URL.Host)
				require.True(t, strings.HasPrefix(req.URL.Path, prefix))
				key := strings.TrimPrefix(req.URL.Path, prefix)
				status, body := 200, ""
				h := make(http.Header)
				auth := req.Header.Get("Authorization")
				switch {
				case auth == "":
					require.Equal(t, http.MethodGet, req.Method)
					status = 403
					if scenario == "public" && key != "" || scenario == "list" && key == "" {
						status = 200
					}
					if scenario == "redirect" {
						status = 307
						h.Set("Location", "https://other.example.com/")
					}
				case scenario == "denied":
					status, body = 403, "synthetic-secret"
				case req.Method == http.MethodPut:
					require.Contains(t, auth, "AWS4-HMAC-SHA256 Credential=synthetic-id/")
					require.Equal(t, "*", req.Header.Get("If-None-Match"))
					require.Empty(t, req.Header.Get("x-amz-acl"))
					data, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.NoError(t, req.Body.Close())
					objects[key] = string(data)
				case req.Method == http.MethodGet:
					body = objects[key]
					if scenario == "corrupt" {
						body = "other"
					}
				case req.Method == http.MethodDelete:
					require.True(t, strings.HasPrefix(key, "probe-"))
					if scenario == "cleanup" {
						status = 403
					} else {
						delete(objects, key)
					}
				default:
					t.Fatal("unexpected request")
				}
				return &http.Response{Request: req, StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
			})
			s := newS3(c, client)
			err = s.Put(t.Context(), "document", []byte("private"))
			if scenario != "path" && scenario != "virtual" {
				require.ErrorIs(t, err, errStorage)
				require.NotContains(t, err.Error(), "synthetic")
				require.NotContains(t, objects, "document")
				return
			}
			require.NoError(t, err)
			require.Equal(t, map[string]string{"document": "private"}, objects)
			_, err = s.Get(t.Context(), "document", 6)
			require.Error(t, err)
			got, err := s.Get(t.Context(), "document", 7)
			require.NoError(t, err)
			require.Equal(t, []byte("private"), got)
		})
	}
}

// Exercise the same public contract without relying on network access.
// The synthetic object service rejects conditional collisions like S3.
func TestPrivateObjectContract(t *testing.T) {
	t.Setenv("SURVEYOS_STORAGE_ROOT", t.TempDir())
	disk, err := Open(Config{Kind: "local", Bucket: "contract"})
	require.NoError(t, err)
	objects := map[string][]byte{}
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		name := req.URL.Path
		var data []byte
		status := 200
		switch {
		case req.Header.Get("Authorization") == "":
			status = 403
		case req.Method == "PUT":
			if objects[name] != nil || req.Header.Get("If-None-Match") != "*" {
				status = 412
				break
			}
			b, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			objects[name] = b
		case req.Method == "GET":
			data = objects[name]
			if data == nil {
				status = 404
			}
		case req.Method == "DELETE":
			delete(objects, name)
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: req}, nil
	})}
	for name, adapter := range map[string]Store{"local": disk, "s3": newS3(testConfig(), client)} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			_, err := adapter.Get(ctx, "missing", 20)
			require.Error(t, err)
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			require.Error(t, adapter.Put(canceled, "record", []byte("lost")))
			require.NoError(t, adapter.Put(ctx, "record", []byte("safe")))
			require.Error(t, adapter.Put(ctx, "record", []byte("lost")))
			_, err = adapter.Get(canceled, "record", 4)
			require.Error(t, err)
			got, err := adapter.Get(ctx, "record", 4)
			require.NoError(t, err)
			require.Equal(t, "safe", string(got))
		})
	}
}

func TestLocalPublicationSync(t *testing.T) {
	for _, failAt := range []int{1, 2, 0} {
		root := t.TempDir()
		calls := 0
		s := local{root, "records", func(dir *os.Root) error {
			calls++
			if calls == 1 {
				require.DirExists(t, filepath.Join(root, "records"))
				require.NoFileExists(t, filepath.Join(root, "records", "item"))
			} else {
				require.FileExists(t, filepath.Join(root, "records", "item"))
			}
			if calls == failAt {
				return os.ErrPermission
			}
			return syncDirectory(dir)
		}}
		err := s.Put(t.Context(), "item", []byte("record"))
		if failAt == 0 {
			require.NoError(t, err)
			require.Equal(t, 2, calls)
		} else {
			require.ErrorIs(t, err, errStorage)
			require.Equal(t, failAt, calls)
		}
	}
}
