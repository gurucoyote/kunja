package httpapi

import (
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gurucoyote/kronach/internal/tracker"
)

func TestWebManifestAndIconsArePublic(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	fresh := &webClient{t: t, base: c.base, client: &http.Client{}}

	resp, err := fresh.client.Get(c.base + "/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/manifest+json") {
		t.Fatalf("manifest content type = %q", ct)
	}
	var manifest struct {
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		StartURL        string `json:"start_url"`
		Scope           string `json:"scope"`
		Display         string `json:"display"`
		BackgroundColor string `json:"background_color"`
		ThemeColor      string `json:"theme_color"`
		Icons           []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("manifest json: %v\n%s", err, raw)
	}
	if manifest.Name != "Aufgaben" || manifest.ShortName != "Aufgaben" {
		t.Fatalf("manifest names = %q / %q", manifest.Name, manifest.ShortName)
	}
	if manifest.StartURL != "/" || manifest.Scope != "/" || manifest.Display != "standalone" {
		t.Fatalf("manifest start/scope/display = %q / %q / %q", manifest.StartURL, manifest.Scope, manifest.Display)
	}
	if manifest.BackgroundColor != "#fafaf8" || manifest.ThemeColor != "#2f4b3c" {
		t.Fatalf("manifest colours = %q / %q", manifest.BackgroundColor, manifest.ThemeColor)
	}
	sizes := map[string]bool{}
	maskable := false
	for _, icon := range manifest.Icons {
		if icon.Type != "image/png" {
			t.Fatalf("icon %s type = %q", icon.Src, icon.Type)
		}
		sizes[icon.Sizes] = true
		if icon.Sizes == "512x512" && icon.Purpose == "maskable" {
			maskable = true
		}
	}
	if !sizes["192x192"] || !sizes["512x512"] || !maskable {
		t.Fatalf("manifest icons = %+v", manifest.Icons)
	}
	if strings.Contains(string(raw), "Kronach") {
		t.Fatalf("manifest contains project name: %s", raw)
	}

	cases := map[string]int{
		"/apple-touch-icon.png": 180,
		"/app-icon-192.png":     192,
		"/app-icon-512.png":     512,
	}
	for path, want := range cases {
		resp, err := fresh.client.Get(c.base + path)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("%s status = %d", path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "image/png" {
			resp.Body.Close()
			t.Fatalf("%s content type = %q", path, ct)
		}
		img, err := png.Decode(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		if b := img.Bounds(); b.Dx() != want || b.Dy() != want {
			t.Fatalf("%s size = %dx%d, want %dx%d", path, b.Dx(), b.Dy(), want, want)
		}
		corner := img.At(0, 0)
		center := img.At(want/2, want/2)
		if corner == center {
			t.Fatalf("%s icon has no visible drawing", path)
		}
		if _, _, _, a := corner.RGBA(); a != 0xffff {
			t.Fatalf("%s corner alpha = %d, want opaque", path, a)
		}
	}
}

func TestWebServiceWorkerIsPublic(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	fresh := &webClient{t: t, base: c.base, client: &http.Client{}}
	resp, err := fresh.client.Get(c.base + "/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sw status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/javascript") {
		t.Fatalf("sw content type = %q", ct)
	}
	if resp.Header.Get("Service-Worker-Allowed") != "/" {
		t.Fatalf("service worker allowed = %q", resp.Header.Get("Service-Worker-Allowed"))
	}
	if !strings.Contains(string(raw), "kronach-static-") || strings.Contains(string(raw), "__BUILD_HASH__") {
		t.Fatalf("service worker missing injected cache version:\n%s", raw)
	}
	if strings.Contains(string(raw), "/api/") && strings.Contains(string(raw), "caches.match(req)") {
		t.Fatalf("service worker must not cache API traffic:\n%s", raw)
	}
}

func TestWebPagesExposeHomeScreenMetadata(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	c.login()
	_, login := (&webClient{t: t, base: c.base, client: &http.Client{}}).get("/login")
	_, dash := c.get("/")
	for name, body := range map[string]string{"login": login, "dashboard": dash} {
		for _, want := range []string{
			`rel="manifest" href="/manifest.webmanifest"`,
			`rel="apple-touch-icon" href="/apple-touch-icon.png"`,
			`name="apple-mobile-web-app-capable" content="yes"`,
			`name="apple-mobile-web-app-title" content="Aufgaben"`,
			`name="apple-mobile-web-app-status-bar-style" content="default"`,
			`name="theme-color" content="#2f4b3c"`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s page missing %s", name, want)
			}
		}
		if strings.Contains(body, "Kronach") {
			t.Fatalf("%s page contains project name", name)
		}
	}
	_, js := c.get("/static/app.js")
	if !strings.Contains(js, `meta[name="base-path"]`) ||
		!strings.Contains(js, `navigator.serviceWorker.register(basePath + "sw.js"`) ||
		!strings.Contains(js, `scope: basePath`) {
		t.Fatalf("app.js does not register the service worker under the configured base path")
	}
}

func (c *webClient) login() {
	c.t.Helper()
	status, body := c.post("/login", url.Values{
		"email": {"martin@example.org"}, "password": {"start-passwort-1"},
	})
	if status != http.StatusOK || !strings.Contains(body, "Aufgaben") {
		c.t.Fatalf("login status=%d body=%s", status, body)
	}
}

func TestWebCustomInstanceTitle(t *testing.T) {
	store, err := tracker.Open(filepath.Join(t.TempDir(), "title.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := New(store)
	s.Title = "GC & Bird Aufgaben"
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &webClient{t: t, base: srv.URL, client: &http.Client{Jar: jar}}
	c.setup()
	c.login()

	resp, err := http.Get(srv.URL + "/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&manifest); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if manifest.Name != "GC & Bird Aufgaben" || manifest.ShortName != "GC & Bird Aufgaben" {
		t.Fatalf("manifest title = %q / %q", manifest.Name, manifest.ShortName)
	}

	_, dash := c.get("/")
	for _, want := range []string{
		`name="apple-mobile-web-app-title" content="GC &amp; Bird Aufgaben"`,
		`<title>Alle Projekte - GC &amp; Bird Aufgaben</title>`,
	} {
		if !strings.Contains(dash, want) {
			t.Fatalf("dashboard missing %s", want)
		}
	}
	_, login := (&webClient{t: t, base: srv.URL, client: &http.Client{}}).get("/login")
	if !strings.Contains(login, `<title>Anmeldung - GC &amp; Bird Aufgaben</title>`) ||
		!strings.Contains(login, `name="apple-mobile-web-app-title" content="GC &amp; Bird Aufgaben"`) {
		t.Fatalf("login page missing custom title")
	}
}
