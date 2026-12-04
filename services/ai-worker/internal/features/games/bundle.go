// Package-local build adapter. Only game workspace files and public browser
// modules enter the bundle. Dependency code runs in the browser preview.
package games

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

const scriptLimit = 256 << 10

var errModuleUnavailable = errors.New("browser package service unavailable")

var npmImport = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*@[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?(/[a-zA-Z0-9._-]+)*$`)

var moduleClient = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || req.URL.Host != "esm.sh" || req.URL.User != nil || len(via) >= 5 {
		return http.ErrUseLastResponse
	}
	return nil
}}

func moduleLocation(a api.OnResolveArgs) (api.OnResolveResult, error) {
	if a.Kind == api.ResolveEntryPoint {
		return api.OnResolveResult{Namespace: "project", Path: a.Path}, nil
	}
	if a.Namespace == "cdn" {
		base, _ := url.Parse(a.Importer)
		u, err := base.Parse(a.Path)
		if err != nil || u.Host != "esm.sh" || u.Scheme != "https" || u.User != nil {
			return api.OnResolveResult{}, fmt.Errorf("browser dependency imports an unsupported origin")
		}
		return api.OnResolveResult{Namespace: "cdn", Path: u.String()}, nil
	}
	if pkg, ok := strings.CutPrefix(a.Path, "npm:"); ok && npmImport.MatchString(pkg) && !strings.Contains(pkg, "/..") {
		return api.OnResolveResult{Namespace: "cdn", Path: "https://esm.sh/" + pkg + "?target=es2022"}, nil
	}
	if strings.HasPrefix(a.Path, "./") || strings.HasPrefix(a.Path, "../") {
		return api.OnResolveResult{Namespace: "project", Path: path.Join(path.Dir(a.Importer), a.Path)}, nil
	}
	return api.OnResolveResult{}, fmt.Errorf("use a relative workspace file or npm:package@exact.version for %q", a.Path)
}

func bundleScript(ctx context.Context, root *os.Root, entry string, client *http.Client) (string, string, error) {
	const inputLimit = 8 << 20
	var mu sync.Mutex
	var serviceErr error
	remaining := int64(inputLimit)
	resolver := api.Plugin{Name: "game-files", Setup: func(build api.PluginBuild) {
		build.OnResolve(api.OnResolveOptions{Filter: ".*"}, moduleLocation)
		build.OnLoad(api.OnLoadOptions{Filter: ".*"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			// Share one byte budget across the whole graph, including parallel imports.
			mu.Lock()
			defer mu.Unlock()
			if remaining <= 0 {
				return api.OnLoadResult{}, fmt.Errorf("game sources exceed 8 MiB")
			}
			if err := ctx.Err(); err != nil {
				return api.OnLoadResult{}, err
			}
			var content string
			loader := api.LoaderJS
			var err error
			switch a.Namespace {
			case "project":
				switch path.Ext(a.Path) {
				case ".ts":
					loader = api.LoaderTS
				case ".tsx":
					loader = api.LoaderTSX
				case ".jsx":
					loader = api.LoaderJSX
				case ".json":
					loader = api.LoaderJSON
				case ".css":
					loader = api.LoaderCSS
				case ".svg", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".mp3", ".ogg", ".wav", ".woff", ".woff2":
					loader = api.LoaderDataURL
				}
				if loader == api.LoaderDataURL {
					var raw []byte
					raw, err = readGameBytes(root, a.Path, remaining)
					content = string(raw)
				} else {
					content, err = readGameFile(root, a.Path, remaining)
				}
			case "cdn":
				content, err = fetchModule(ctx, client, a.Path, remaining)
				if errors.Is(err, errModuleUnavailable) {
					serviceErr = err
				}
			default:
				return api.OnLoadResult{}, fmt.Errorf("unsupported game module")
			}
			if err != nil {
				return api.OnLoadResult{}, err
			}
			remaining -= int64(len(content))
			return api.OnLoadResult{Contents: &content, Loader: loader}, nil
		})
	}}
	out := api.Build(api.BuildOptions{
		EntryPoints: []string{entry}, Plugins: []api.Plugin{resolver}, Bundle: true, Outfile: "bundle.js",
		Platform: api.PlatformBrowser, Format: api.FormatIIFE, Target: api.ES2022, TsconfigRaw: "{}",
		MinifyWhitespace: true, MinifySyntax: true, MinifyIdentifiers: true, LegalComments: api.LegalCommentsInline,
	})
	if serviceErr != nil {
		return "", "", serviceErr
	}
	if len(out.Errors) > 0 {
		return "", "", fmt.Errorf("game bundle: %s", out.Errors[0].Text)
	}
	var script, css string
	for _, f := range out.OutputFiles {
		switch path.Ext(f.Path) {
		case ".js":
			script = string(f.Contents)
		case ".css":
			css = string(f.Contents)
		}
	}
	if len(script) == 0 || len(script) > scriptLimit {
		return "", "", fmt.Errorf("bundled game script must fit in 256 KiB")
	}
	return script, css, nil
}

func fetchModule(ctx context.Context, client *http.Client, address string, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", errModuleUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
		return "", errModuleUnavailable
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("browser module %s returned HTTP %d", req.URL.Path, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return "", errModuleUnavailable
	}
	if int64(len(data)) > limit {
		return "", fmt.Errorf("browser module exceeds the download budget")
	}
	return string(data), nil
}
