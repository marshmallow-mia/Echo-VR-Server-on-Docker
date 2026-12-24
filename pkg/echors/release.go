// Package echors finds, downloads and installs releases of Echo-RS
// (github.com/echo-vrce/Echo-RS), the Echo VR game server.
package echors

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"
)

// DefaultRepo is the upstream repository.
const DefaultRepo = "echo-vrce/Echo-RS"

// Name is what the server is called in messages.
const Name = "Echo-RS"

// MinVersion is the oldest release offered: the first one tried with the
// supervisor, which reads its status file, account file and log lines.
var MinVersion = MustParseVersion("v0.8.4")

// Release is one Echo-RS release.
type Release struct {
	Tag        string
	Version    Version
	Prerelease bool
	Published  time.Time
	Notes      string
	Asset      Asset  // the server for this machine's processor
	Blocked    string // why it can't be installed
}

// Asset is a downloadable release file.
type Asset struct {
	Name   string
	URL    string
	Size   int64
	SHA256 string // from GitHub's asset digest
}

// AssetName is the server's zip in a release for a Go architecture ("" when
// Echo-RS has none for it).
func AssetName(arch string) string {
	switch arch {
	case "amd64":
		return "echo-rust-server-linux.zip"
	case "arm64":
		return "echo-rust-server-linux-arm64.zip"
	}
	return ""
}

// Client talks to the GitHub releases API.
type Client struct {
	Repo    string
	BaseURL string // default https://api.github.com
	Arch    string // default this machine's
	Token   string // optional, raises the rate limit
	HTTP    *http.Client
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Body       string    `json:"body"`
	Assets     []struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
		URL    string `json:"browser_download_url"`
	} `json:"assets"`
}

// List returns the releases from MinVersion on, newest first. Ones that can't
// be installed are included with Blocked set, so a UI can say why.
func (c *Client) List(ctx context.Context) ([]Release, error) {
	base, repo, arch := c.BaseURL, c.Repo, c.Arch
	if base == "" {
		base = "https://api.github.com"
	}
	if repo == "" {
		repo = DefaultRepo
	}
	if arch == "" {
		arch = runtime.GOARCH
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/repos/%s/releases?per_page=50", base, repo), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	// GitHub occasionally times out; retry network errors and 5xx.
	var resp *http.Response
	for attempt := 0; ; attempt++ {
		resp, err = c.httpClient().Do(req)
		if err == nil && resp.StatusCode < 500 {
			break
		}
		if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("GitHub releases: %s", resp.Status)
		}
		if attempt == 3 || ctx.Err() != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 3 * time.Second):
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub releases: %s", resp.Status)
	}
	var raw []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	var out []Release
	for _, r := range raw {
		v, err := ParseVersion(r.Tag)
		if err != nil || r.Draft || v.Less(MinVersion) {
			continue
		}
		rel := Release{Tag: r.Tag, Version: v, Prerelease: r.Prerelease, Published: r.Published, Notes: r.Body}
		want := AssetName(arch)
		for _, a := range r.Assets {
			if want != "" && a.Name == want {
				rel.Asset = Asset{Name: a.Name, URL: a.URL, Size: a.Size, SHA256: strings.TrimPrefix(a.Digest, "sha256:")}
			}
		}
		switch {
		case rel.Asset.URL == "":
			rel.Blocked = "no server for this machine (" + arch + ") in this release"
		case len(rel.Asset.SHA256) != 64 || !strings.Contains(strings.Join(digests(r), " "), "sha256:"+rel.Asset.SHA256):
			rel.Blocked = "GitHub reports no checksum for the server"
		}
		out = append(out, rel)
	}
	sort.Slice(out, func(i, j int) bool { return out[j].Version.Less(out[i].Version) })
	return out, nil
}

func digests(r ghRelease) []string {
	var out []string
	for _, a := range r.Assets {
		out = append(out, a.Digest)
	}
	return out
}

// Find returns the release with the given tag.
func (c *Client) Find(ctx context.Context, tag string) (Release, error) {
	all, err := c.List(ctx)
	if err != nil {
		return Release{}, err
	}
	for _, r := range all {
		if r.Tag == tag {
			return r, nil
		}
	}
	return Release{}, fmt.Errorf("Echo-RS %s not found (or older than %s)", tag, MinVersion)
}
