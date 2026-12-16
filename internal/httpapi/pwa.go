package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io/fs"
	"net/http"
	"strings"
)

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

type webManifestData struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	ShortName       string         `json:"short_name"`
	Description     string         `json:"description"`
	StartURL        string         `json:"start_url"`
	Scope           string         `json:"scope"`
	Display         string         `json:"display"`
	BackgroundColor string         `json:"background_color"`
	ThemeColor      string         `json:"theme_color"`
	Icons           []manifestIcon `json:"icons"`
}

var webBuildHash = computeWebBuildHash()

func computeWebBuildHash() string {
	h := sha256.New()
	_ = fs.WalkDir(webAssets, "web", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, readErr := fs.ReadFile(webAssets, path)
		if readErr != nil {
			return readErr
		}
		_, _ = h.Write([]byte(path))
		_, _ = h.Write(body)
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)[:8])
}

func (s *Server) webManifest(w http.ResponseWriter, r *http.Request) {
	title := s.appTitle()
	base := s.webBase()
	manifest := webManifestData{
		ID:              base,
		Name:            title,
		ShortName:       title,
		Description:     "Aufgaben, Projekte und Kalender.",
		StartURL:        base,
		Scope:           base,
		Display:         "standalone",
		BackgroundColor: "#fafaf8",
		ThemeColor:      "#2f4b3c",
		Icons: []manifestIcon{
			{Src: s.path("/app-icon-192.png"), Sizes: "192x192", Type: "image/png"},
			{Src: s.path("/app-icon-512.png"), Sizes: "512x512", Type: "image/png"},
			{Src: s.path("/app-icon-512.png"), Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(manifest)
}

func (s *Server) webAppIcon(w http.ResponseWriter, r *http.Request) {
	size := 180
	switch {
	case strings.HasSuffix(r.URL.Path, "/app-icon-192.png"):
		size = 192
	case strings.HasSuffix(r.URL.Path, "/app-icon-512.png"):
		size = 512
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_ = png.Encode(w, buildAppIcon(size))
}

func (s *Server) webServiceWorker(w http.ResponseWriter, r *http.Request) {
	js := strings.ReplaceAll(webSWJS, "__BUILD_HASH__", webBuildHash)
	js = strings.ReplaceAll(js, "__BASE_PATH__", s.webBase())
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Service-Worker-Allowed", s.webBase())
	w.Header().Set("Cache-Control", "max-age=0, must-revalidate")
	w.Header().Set("ETag", `"`+webBuildHash+`"`)
	_, _ = w.Write([]byte(js))
}

func buildAppIcon(size int) image.Image {
	if size < 64 {
		size = 64
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{0x2f, 0x4b, 0x3c, 0xff}}, image.Point{}, draw.Src)

	inset := size / 7
	panel := image.Rect(inset, inset, size-inset, size-inset)
	draw.Draw(img, panel, &image.Uniform{C: color.RGBA{0xfa, 0xfa, 0xf8, 0xff}}, image.Point{}, draw.Src)

	lineWidth := max(4, size/20)
	lineGap := max(8, size/12)
	lineLeft := inset + size/9
	lineRight := size - inset - size/9
	rowsHeight := 2*lineGap + lineWidth*2
	startY := inset + (size-2*inset-rowsHeight)/2
	lineColor := color.RGBA{0x1d, 0x1f, 0x22, 0xff}
	accentColor := color.RGBA{0x2f, 0x4b, 0x3c, 0xff}
	checkColor := color.RGBA{0x8a, 0x3b, 0x2e, 0xff}

	for i := range 3 {
		y := startY + i*lineGap
		box := image.Rect(lineLeft, y, lineLeft+lineWidth*2, y+lineWidth*2)
		boxColor := accentColor
		if i == 1 {
			boxColor = checkColor
		}
		draw.Draw(img, box, &image.Uniform{C: boxColor}, image.Point{}, draw.Src)
		lineRect := image.Rect(lineLeft+lineWidth*3, y+lineWidth/2, lineRight, y+lineWidth+lineWidth/2)
		draw.Draw(img, lineRect, &image.Uniform{C: lineColor}, image.Point{}, draw.Src)
	}
	return img
}
