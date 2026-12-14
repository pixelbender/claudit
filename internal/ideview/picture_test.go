package ideview

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/pixelbender/claudit/internal/ide"
	"github.com/pixelbender/claudit/internal/picture"
)

// The editor draws a picture tab as the picture over its caption, a text tab as text; without
// a cache, the caption alone.
func TestEditorPicture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pic.png")
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()

	st := sampleState()
	st.Tabs = append(st.Tabs, &ide.Tab{Path: path, Title: "pic.png", Picture: true})
	st.Agents[0].File = path
	pics := picture.New()
	pics.SetProfile(colorprofile.TrueColor)
	o := Options{Pictures: pics}
	render := func() string {
		pics.Frame()
		out := Render(st, o, 120, 30)
		pics.Wait()
		return out
	}
	render()
	out := render()
	if !strings.Contains(out, "▀") || !strings.Contains(ansi.Strip(out), "pic.png · 8×8 · ") {
		t.Fatalf("picture tab:\n%s", ansi.Strip(out))
	}
	checkSize(t, "picture", out, 120, 30)

	st.FindTab(path).Picture = false
	if out := render(); strings.Contains(out, "▀") {
		t.Fatalf("a text tab drew the picture:\n%s", ansi.Strip(out))
	}

	st.FindTab(path).Picture = true
	o.Pictures = nil
	if out := ansi.Strip(Render(st, o, 120, 30)); strings.Contains(out, "▀") || !strings.Contains(out, "pic.png") {
		t.Fatalf("without a cache:\n%s", out)
	}
}
