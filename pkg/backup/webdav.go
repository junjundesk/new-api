package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WebDAV confines all requests to a configured directory. Server-supplied
// hrefs are never used as request URLs, including during retention cleanup.
type WebDAV struct {
	client   *http.Client
	base     url.URL
	folder   url.URL
	username string
	password string
	site     string
}

type RemoteFile struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	CreatedAt int64  `json:"created_at"`
	Manual    bool   `json:"manual"`
}

const timestampFormat = "20060102T150405Z"

var ErrChecksumMismatch = errors.New("WebDAV backup checksum mismatch")

var backupName = regexp.MustCompile(`^(?:newapi_[a-z0-9.-]{1,100}_)?new-api_([0-9a-f]{32})_([0-9]{8}T[0-9]{6}Z)_(manual|auto)_([0-9a-f]{64})\.tar\.gz(?:\.age)?$`)
var siteName = regexp.MustCompile(`^[0-9a-f]{32}$`)

func NewWebDAV(endpoint, directory, username, password, site string, transport *http.Transport) (*WebDAV, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(endpoint) > 2048 {
		return nil, errors.New("use an HTTPS WebDAV URL without credentials, query or fragment")
	}
	if !siteName.MatchString(site) || transport == nil || username == "" || strings.ContainsAny(username, ":\r\n") || password == "" {
		return nil, errors.New("invalid WebDAV account or backup site")
	}
	directory = strings.Trim(directory, "/")
	if directory == "" || len(directory) > 512 || strings.Count(directory, "/") >= 10 || strings.Contains(directory, "//") {
		return nil, errors.New("specify a non-root WebDAV backup directory")
	}
	for _, part := range strings.Split(u.Path+"/"+directory, "/") {
		if part == "." || part == ".." || strings.ContainsAny(part, "\\%?#\x00\r\n") {
			return nil, errors.New("invalid WebDAV path")
		}
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/"
	u.RawPath = ""
	folder := *u
	folder.Path += directory + "/"
	return &WebDAV{
		base: *u, folder: folder, username: username, password: password, site: site,
		client: &http.Client{Transport: transport, Timeout: 30 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (d *WebDAV) Close() { d.client.CloseIdleConnections() }

func (d *WebDAV) parseName(name string) (RemoteFile, error) {
	parts := backupName.FindStringSubmatch(name)
	if parts == nil || parts[1] != d.site {
		return RemoteFile{}, errors.New("invalid backup name or site")
	}
	created, err := time.Parse(timestampFormat, parts[2])
	if err != nil {
		return RemoteFile{}, errors.New("invalid backup timestamp")
	}
	return RemoteFile{Name: name, CreatedAt: created.Unix(), Manual: parts[3] == "manual", SHA256: parts[4]}, nil
}

type davError struct {
	method string
	status int
}

func (e davError) Error() string {
	if e.status == 0 {
		return "WebDAV " + e.method + " failed; check TLS, address and network policy"
	}
	return fmt.Sprintf("WebDAV %s: HTTP %d", e.method, e.status)
}

// Only configured directory paths, validated backup names and locally generated
// temporary names reach this function. Never send credentials above the DAV root.
func (d *WebDAV) request(ctx context.Context, method, path string, body io.Reader, size int64, headers map[string]string, statuses ...int) (*http.Response, error) {
	if !strings.HasPrefix(path, d.base.Path) {
		return nil, errors.New("invalid WebDAV request path")
	}
	target := d.base
	target.Path = path
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, errors.New("invalid WebDAV request")
	}
	req.ContentLength = size
	req.SetBasicAuth(d.username, d.password)
	req.Header.Set("Accept-Encoding", "identity")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, davError{method, 0}
	}
	for _, s := range statuses {
		if res.StatusCode == s {
			return res, nil
		}
	}
	res.Body.Close()
	return nil, davError{method, res.StatusCode}
}

type davProperties struct {
	Status       string `xml:"status"`
	Size         string `xml:"prop>getcontentlength"`
	ResourceType *struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"prop>resourcetype"`
}

func (p davProperties) ok() bool {
	status := strings.Fields(p.Status)
	return len(status) >= 2 && status[1] == "200"
}

type davResponse struct {
	Href   string          `xml:"href"`
	Status string          `xml:"status"`
	Props  []davProperties `xml:"propstat"`
}

func (d *WebDAV) propfind(ctx context.Context, path, depth string) ([]davResponse, error) {
	const query = `<propfind xmlns="DAV:"><prop><getcontentlength/><resourcetype/></prop></propfind>`
	res, err := d.request(ctx, "PROPFIND", path, strings.NewReader(query), int64(len(query)), map[string]string{"Depth": depth, "Content-Type": "application/xml"}, 207)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var listing struct {
		XMLName   xml.Name      `xml:"multistatus"`
		Responses []davResponse `xml:"response"`
	}
	const maxListing = 8 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxListing+1))
	if err != nil || len(data) > maxListing || xml.Unmarshal(data, &listing) != nil {
		return nil, errors.New("invalid or oversized WebDAV listing")
	}
	return listing.Responses, nil
}

func (d *WebDAV) directoryExists(ctx context.Context, path string) (bool, error) {
	entries, err := d.propfind(ctx, path, "0")
	if err != nil {
		var failure davError
		if errors.As(err, &failure) && (failure.status == 404 || failure.status == 409) {
			return false, nil
		}
		return false, err
	}
	for _, entry := range entries {
		status := strings.Fields(entry.Status)
		if len(status) >= 2 && (status[1] == "404" || status[1] == "409") {
			return false, nil
		}
		for _, props := range entry.Props {
			if !props.ok() || props.ResourceType == nil {
				continue
			}
			if props.ResourceType.Collection == nil {
				return false, errors.New("WebDAV path exists but is not a directory")
			}
			return true, nil
		}
	}
	return false, errors.New("WebDAV did not return a directory resource type")
}

func (d *WebDAV) createDirectory(ctx context.Context, path string) error {
	// Some gateways require MKCOL without a trailing slash. On conflict,
	// check for a concurrent creation before trying the alternative form.
	var conflict davError
	for _, target := range []string{path, strings.TrimSuffix(path, "/")} {
		res, err := d.request(ctx, "MKCOL", target, nil, 0, nil, 200, 201, 204, 405, 409)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode == http.StatusCreated {
			return nil
		}
		exists, err := d.directoryExists(ctx, path)
		if err != nil || exists {
			return err
		}
		if res.StatusCode == 200 || res.StatusCode == 204 {
			return errors.New("WebDAV did not create the requested directory")
		}
		conflict = davError{"MKCOL", res.StatusCode}
	}
	return fmt.Errorf("%w; check the WebDAV base URL and storage mount", conflict)
}

func (d *WebDAV) EnsureDirectory(ctx context.Context) error {
	// A normal backup needs only one depth-zero request. If the target is
	// missing, skip existing mounts and create only absent children in order.
	exists, err := d.directoryExists(ctx, d.folder.Path)
	if err != nil || exists {
		return err
	}
	relative := strings.TrimSuffix(strings.TrimPrefix(d.folder.Path, d.base.Path), "/")
	path := d.base.Path
	for i, part := range strings.Split(relative, "/") {
		path += part + "/"
		if path != d.folder.Path {
			exists, err := d.directoryExists(ctx, path)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
		}
		if err := d.createDirectory(ctx, path); err != nil {
			return fmt.Errorf("WebDAV directory level %d: %w", i+1, err)
		}
	}
	return nil
}

func (d *WebDAV) List(ctx context.Context) ([]RemoteFile, error) {
	entries, err := d.propfind(ctx, d.folder.Path, "1")
	if err != nil {
		return nil, err
	}
	files := make([]RemoteFile, 0)
	seen := make(map[string]bool)
	for _, entry := range entries {
		u, err := url.Parse(entry.Href)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Host != "" && !strings.EqualFold(u.Host, d.folder.Host)) {
			continue
		}
		name, ok := strings.CutPrefix(u.Path, d.folder.Path)
		if !ok || seen[name] {
			continue
		}
		file, err := d.parseName(name)
		if err != nil {
			continue
		}
		for _, props := range entry.Props {
			if !props.ok() || (props.ResourceType != nil && props.ResourceType.Collection != nil) {
				continue
			}
			size, err := strconv.ParseInt(strings.TrimSpace(props.Size), 10, 64)
			if err != nil || size <= 0 {
				continue
			}
			file.Size = size
			files = append(files, file)
			seen[name] = true
			break
		}
	}
	// A site can change domains. Prefix order must never drive retention.
	sort.Slice(files, func(i, j int) bool {
		if files[i].CreatedAt == files[j].CreatedAt {
			return files[i].Name > files[j].Name
		}
		return files[i].CreatedAt > files[j].CreatedAt
	})
	return files, nil
}

func (d *WebDAV) Open(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	if _, err := d.parseName(name); err != nil {
		return nil, 0, err
	}
	res, err := d.request(ctx, "GET", d.folder.Path+name, nil, 0, nil, 200)
	if err != nil {
		return nil, 0, err
	}
	return res.Body, res.ContentLength, nil
}

func (d *WebDAV) Verify(ctx context.Context, name string) error {
	file, err := d.parseName(name)
	if err != nil {
		return err
	}
	return d.checksum(ctx, name, file.SHA256, -1)
}

func (d *WebDAV) checksum(ctx context.Context, name, expected string, size int64) error {
	res, err := d.request(ctx, "GET", d.folder.Path+name, nil, 0, nil, 200)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var src io.Reader = res.Body
	if size >= 0 {
		src = io.LimitReader(src, size+1)
	}
	sum := sha256.New()
	n, err := io.Copy(sum, src)
	if err != nil {
		return davError{"GET", 0}
	}
	if (size >= 0 && n != size) || hex.EncodeToString(sum.Sum(nil)) != expected {
		return ErrChecksumMismatch
	}
	return nil
}

func (d *WebDAV) Delete(ctx context.Context, name string) error {
	if _, err := d.parseName(name); err != nil {
		return err
	}
	return d.remove(ctx, name)
}

func (d *WebDAV) remove(ctx context.Context, name string) error {
	res, err := d.request(ctx, "DELETE", d.folder.Path+name, nil, 0, nil, 200, 204)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func (d *WebDAV) Test(ctx context.Context) error {
	if err := d.EnsureDirectory(ctx); err != nil {
		return err
	}
	if _, err := d.List(ctx); err != nil {
		return err
	}
	probe := []byte(rand.Text())
	sum := sha256.Sum256(probe)
	name := "new-api-probe-" + rand.Text()
	if err := d.publish(ctx, name, bytes.NewReader(probe), int64(len(probe)), hex.EncodeToString(sum[:])); err != nil {
		return err
	}
	return d.remove(ctx, name)
}

// Upload verifies the temporary object with a full read-back before MOVE.
// Retry transient transport, rate-limit and server failures, not auth errors.
func (d *WebDAV) Upload(ctx context.Context, path, digest, siteHost string, manual bool, created time.Time) (RemoteFile, error) {
	kind := "auto"
	if manual {
		kind = "manual"
	}
	base := fmt.Sprintf("new-api_%s_%s_%s_%s.tar.gz", d.site, created.UTC().Format(timestampFormat), kind, digest)
	name := "newapi_" + siteHost + "_" + base
	file, err := d.parseName(name)
	if err != nil {
		return RemoteFile{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return RemoteFile{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return RemoteFile{}, err
	}
	file.Size = info.Size()
	for attempt := 0; ; attempt++ {
		err = d.publish(ctx, name, io.NewSectionReader(f, 0, file.Size), file.Size, digest)
		if err == nil {
			return file, nil
		}
		var failure davError
		if attempt >= 2 || !errors.As(err, &failure) || (failure.status != 0 && failure.status != 429 && failure.status < 500) {
			return RemoteFile{}, err
		}
		select {
		case <-ctx.Done():
			return RemoteFile{}, ctx.Err()
		case <-time.After(time.Second << attempt):
		}
	}
}

func (d *WebDAV) publish(ctx context.Context, name string, src io.Reader, size int64, digest string) error {
	tmp := "new-api-upload-" + rand.Text() + ".part"
	res, err := d.request(ctx, "PUT", d.folder.Path+tmp, src, size, map[string]string{"If-None-Match": "*", "Content-Type": "application/octet-stream"}, 200, 201, 204)
	if err != nil {
		return err
	}
	res.Body.Close()
	published := false
	defer func() {
		if !published {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = d.remove(cleanup, tmp)
		}
	}()
	if err := d.checksum(ctx, tmp, digest, size); err != nil {
		return err
	}
	dest := d.folder
	dest.Path += name
	res, err = d.request(ctx, "MOVE", d.folder.Path+tmp, nil, 0, map[string]string{"Destination": dest.String(), "Overwrite": "F"}, 201, 204)
	if err != nil {
		return err
	}
	res.Body.Close()
	published = true
	return nil
}

// Prune requires the freshly uploaded auto backup to be visible with the
// correct size. If a listing is stale, do not risk deleting a good backup.
func (d *WebDAV) Prune(ctx context.Context, published RemoteFile, keep int) error {
	if published.Manual || keep < 1 {
		return nil
	}
	files, err := d.List(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, file := range files {
		if file == published {
			found = true
			break
		}
	}
	if !found {
		return errors.New("new backup not visible in WebDAV listing; retention skipped")
	}
	kept := 1
	verified := false
	for _, file := range files {
		// Do not rotate away old encrypted archives when changing formats.
		if file.Manual || strings.HasSuffix(file.Name, ".age") || file.CreatedAt >= published.CreatedAt {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		// MOVE can be implemented as copy-and-delete by object gateways.
		// Verify the final object too before the first irreversible deletion.
		if !verified {
			if err := d.checksum(ctx, published.Name, published.SHA256, published.Size); err != nil {
				return err
			}
			verified = true
		}
		if err := d.Delete(ctx, file.Name); err != nil {
			return err
		}
	}
	return nil
}
