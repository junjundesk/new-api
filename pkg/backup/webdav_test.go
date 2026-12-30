package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/webdav"
)

const testSite = "0123456789abcdef0123456789abcdef"

func testDAV(t *testing.T, handler http.Handler, folder, site string) *WebDAV {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		user, password, ok := req.BasicAuth()
		if !ok || user != "alice" || password != "test-password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, req)
	}))
	t.Cleanup(server.Close)
	client, err := NewWebDAV(server.URL+"/dav/", folder, "alice", "test-password", site, server.Client().Transport.(*http.Transport))
	require.NoError(t, err)
	t.Cleanup(client.Close)
	return client
}

func TestDAVTestCreatesMissingFoldersUnderExistingMount(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	require.NoError(t, fs.Mkdir(ctx, "/网盘", 0700))
	handler := &webdav.Handler{Prefix: "/dav", FileSystem: fs, LockSystem: webdav.NewMemLS()}
	d := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A virtual mount is readable, but trying to create it is a conflict.
		if r.Method == "MKCOL" && strings.TrimSuffix(r.URL.Path, "/") == "/dav/网盘" {
			t.Errorf("attempted to recreate an existing mount")
			w.WriteHeader(http.StatusConflict)
			return
		}
		handler.ServeHTTP(w, r)
	}), "/网盘/站点 数据/自动备份/", testSite)
	require.NoError(t, d.Test(ctx))
	info, err := fs.Stat(ctx, "/网盘/站点 数据/自动备份")
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	require.NoError(t, d.Test(ctx))
}

func TestDAVCreateHandlesConflictWhenAnotherClientCreatedDirectory(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	handler := &webdav.Handler{Prefix: "/dav", FileSystem: fs, LockSystem: webdav.NewMemLS()}
	d := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "MKCOL" {
			if err := fs.Mkdir(ctx, "/backup", 0700); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusConflict)
			return
		}
		handler.ServeHTTP(w, r)
	}), "backup", testSite)
	require.NoError(t, d.Test(ctx))
}

func TestDAVDirectoryConflictsAreNotSilentlyAccepted(t *testing.T) {
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusConflict, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			d := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/dav/missing") {
					t.Errorf("unexpected request outside remote directory: %s", r.URL.Path)
				}
				if r.Method == "MKCOL" {
					w.WriteHeader(status)
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}), "missing", testSite)
			err := d.EnsureDirectory(t.Context())
			require.ErrorContains(t, err, fmt.Sprintf("MKCOL: HTTP %d", status))
			assert.NotContains(t, err.Error(), "test-password")
		})
	}
}

func TestDAVRejectsFileInsteadOfCollection(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	f, err := fs.OpenFile(ctx, "/backup", os.O_WRONLY|os.O_CREATE, 0600)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	d := testDAV(t, &webdav.Handler{Prefix: "/dav", FileSystem: fs, LockSystem: webdav.NewMemLS()}, "backup", testSite)
	require.ErrorContains(t, d.EnsureDirectory(ctx), "not a directory")
	info, err := fs.Stat(ctx, "/backup")
	require.NoError(t, err)
	assert.False(t, info.IsDir())
}

func TestDAVPublishVerifyAndScopedRetention(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	h := &webdav.Handler{Prefix: "/dav", FileSystem: fs, LockSystem: webdav.NewMemLS()}
	d := testDAV(t, h, "/数据 备份/site/", testSite)
	other := testDAV(t, h, "/数据 备份/site/", strings.Repeat("9", 32))
	require.NoError(t, d.Test(ctx))
	list, err := d.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, list)
	data := []byte("authenticated archive fixture")
	path := filepath.Join(t.TempDir(), "archive")
	require.NoError(t, os.WriteFile(path, data, 0600))
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	created := time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC)
	old, err := d.Upload(ctx, path, digest, "z.example.org", false, created)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(old.Name, "newapi_z.example.org_"))
	assert.True(t, strings.HasSuffix(old.Name, ".tar.gz"))
	legacyName := "new-api_" + testSite + "_20260501T000000Z_auto_" + digest + ".tar.gz.age"
	require.NoError(t, d.publish(ctx, legacyName, bytes.NewReader(data), int64(len(data)), digest))
	manual, err := d.Upload(ctx, path, digest, "192.0.2.25", true, created)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(manual.Name, "newapi_192.0.2.25_"))
	foreign, err := other.Upload(ctx, path, digest, "z.example.org", false, created)
	require.NoError(t, err)
	newer, err := d.Upload(ctx, path, digest, "a.example.org", false, created.Add(time.Hour))
	require.NoError(t, err)
	latest, err := d.Upload(ctx, path, digest, "b.example.org", false, created.Add(2*time.Hour))
	require.NoError(t, err)
	missing := latest
	missing.Size++
	require.Error(t, d.Prune(ctx, missing, 1))
	require.NoError(t, d.Verify(ctx, old.Name))
	// The listing still reports the right size, but the published object
	// may no longer be intact when retention starts.
	corrupt := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, latest.Name) {
			_, _ = w.Write(bytes.Repeat([]byte("?"), len(data)))
			return
		}
		h.ServeHTTP(w, r)
	}), "/数据 备份/site/", testSite)
	require.ErrorContains(t, corrupt.Prune(ctx, latest, 1), "checksum mismatch")
	require.NoError(t, d.Verify(ctx, old.Name))
	require.NoError(t, d.Prune(ctx, latest, 2))
	files, err := d.List(ctx)
	require.NoError(t, err)
	require.Len(t, files, 4)
	assert.Equal(t, []RemoteFile{latest, newer, manual}, files[:3])
	assert.Equal(t, legacyName, files[3].Name)
	require.NoError(t, d.Verify(ctx, legacyName))
	require.Error(t, d.Verify(ctx, old.Name))
	require.Error(t, d.Delete(ctx, foreign.Name))
	require.NoError(t, other.Verify(ctx, foreign.Name))
	body, size, err := d.Open(ctx, manual.Name)
	require.NoError(t, err)
	defer body.Close()
	got, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, int64(len(data)), size)
	assert.Equal(t, data, got)
	require.NoError(t, d.Delete(ctx, manual.Name))
	require.Error(t, d.Verify(ctx, manual.Name))
}

func TestDAVRejectsCorruptUploadWithoutPublishingOrLosingOldBackup(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	h := &webdav.Handler{Prefix: "/dav", FileSystem: fs, LockSystem: webdav.NewMemLS()}
	d := testDAV(t, h, "/backups/", testSite)
	require.NoError(t, d.EnsureDirectory(ctx))
	path := filepath.Join(t.TempDir(), "archive")
	require.NoError(t, os.WriteFile(path, []byte("test"), 0600))
	hash := sha256.Sum256([]byte("test"))
	digest := hex.EncodeToString(hash[:])
	old, err := d.Upload(ctx, path, digest, "example.org", false, time.Unix(1, 0))
	require.NoError(t, err)
	broken := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			_, _ = io.WriteString(w, "xxxx")
			return
		}
		h.ServeHTTP(w, r)
	}), "/backups/", testSite)
	_, err = broken.Upload(ctx, path, digest, "example.org", false, time.Unix(2, 0))
	require.ErrorContains(t, err, "checksum mismatch")
	require.ErrorContains(t, broken.Verify(ctx, old.Name), "checksum mismatch")
	require.NoError(t, d.Verify(ctx, old.Name))
	dir, err := fs.OpenFile(ctx, "/backups", os.O_RDONLY, 0)
	require.NoError(t, err)
	defer dir.Close()
	entries, err := dir.Readdir(-1)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, old.Name, entries[0].Name())
}

func TestDAVRejectsUnsafeTargetsAndFollowsNoRedirects(t *testing.T) {
	for _, tc := range [][2]string{{"http://example.org/dav/", "/folder/"}, {"https://u:p@example.org/", "/folder/"}, {"https://example.org/dav?token=test", "/folder/"}, {"https://example.org/", "../data"}, {"https://example.org/", "/%2e%2e/"}, {"https://example.org/", "/"}} {
		_, err := NewWebDAV(tc[0], tc[1], "user", "password", testSite, &http.Transport{})
		require.Error(t, err)
	}
	d := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dav/backup/" {
			t.Errorf("unexpected redirect to %s", r.URL.Path)
		}
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	}), "backup", testSite)
	require.ErrorContains(t, d.Test(t.Context()), "307")
	require.Error(t, d.Delete(t.Context(), "../other"))
	base := "new-api_" + testSite + "_20260501T000000Z_auto_" + strings.Repeat("b", 64) + ".tar.gz"
	for _, prefix := range []string{"newapi_../folder_", "newapi_bad%2fhost_", "newapi_invalid:123_", "newapi_bad\\host_"} {
		require.ErrorContains(t, d.Delete(t.Context(), prefix+base), "invalid backup name")
	}
	_, _, err := d.Open(t.Context(), "/unrelated.txt")
	require.Error(t, err)
}

func TestDAVListingIgnoresForeignPathsAndDuplicates(t *testing.T) {
	name := "new-api_" + testSite + "_20260201T010203Z_auto_" + strings.Repeat("b", 64) + ".tar.gz.age"
	var listing bytes.Buffer
	listing.WriteString(`<multistatus xmlns="DAV:">`)
	for _, href := range []string{"/dav/backups/" + name, "/dav/backups/" + name, "https://foreign.invalid/dav/backups/" + name, "/dav/backups/../" + name, "/dav/backups/" + name + ".part"} {
		fmt.Fprintf(&listing, `<response><href>%s</href><propstat><prop><getcontentlength>13</getcontentlength></prop><status>HTTP/1.1 200 OK</status></propstat></response>`, href)
	}
	listing.WriteString("</multistatus>")
	d := testDAV(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(207); _, _ = w.Write(listing.Bytes()) }), "backups", testSite)
	files, err := d.List(t.Context())
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, name, files[0].Name)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, d.Test(ctx), context.Canceled)
}
