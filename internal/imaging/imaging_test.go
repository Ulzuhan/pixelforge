package imaging

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// testdata/node-disposition.json holds cabeceraNombre()'s output in Node for
// each name: [removebg ("inline", "-nobg.png"), vectorize ("attachment", ".svg")].
func TestContentDispositionMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/node-disposition.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors map[string][2]string
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for name, want := range vectors {
		if got := ContentDisposition("inline", name, "-nobg.png"); got != want[0] {
			t.Errorf("%q inline:\n got %s\nwant %s", name, got, want[0])
		}
		if got := ContentDisposition("attachment", name, ".svg"); got != want[1] {
			t.Errorf("%q attachment:\n got %s\nwant %s", name, got, want[1])
		}
	}
}

// Where the 80-unit cut splits a surrogate pair Node threw (a 500); here the
// half becomes U+FFFD, one "_" in the ASCII fallback. Declared.
func TestCutThroughAnEmoji(t *testing.T) {
	name := strings.Repeat("a", 79) + "🦊.png"
	got := ContentDisposition("inline", name, ".svg")
	want := `inline; filename="` + strings.Repeat("a", 79) + `_.svg"; filename*=UTF-8''` + strings.Repeat("a", 79) + `%EF%BF%BD.svg`
	if got != want {
		t.Errorf("got %s", got)
	}
}

func TestLooksLikeImage(t *testing.T) {
	pad := func(s string) []byte { return []byte((s + "000000000000")[:12]) }
	yes := [][]byte{
		pad("\x89PNG\r\n\x1a\n"), pad("\xff\xd8\xff"), pad("GIF8"), pad("BM"), pad("II*\x00"), pad("MM\x00*"),
		[]byte("RIFF\x00\x00\x00\x00WEBP"),
		[]byte("\xd2\xc9\xc6\xc6\x00\x00\x00\x00\xd7\xc5\xc2\xd0"), // "RIFF…WEBP" with the high bits set: ascii() drops them
	}
	for _, b := range yes {
		if !LooksLikeImage(b, int64(len(b))) {
			t.Errorf("%q should pass", b)
		}
	}
	no := [][]byte{pad("PK\x03\x04"), pad("<svg"), []byte("\x89PNG\r\n\x1a\n"), pad("RIFFxxxxAVI ")}
	for _, b := range no {
		if LooksLikeImage(b, int64(len(b))) {
			t.Errorf("%q should not pass", b)
		}
	}
}

func TestAcceptedAndExt(t *testing.T) {
	if !Accepted("image/jpg", "x") || !Accepted("text/plain", "X.TIFF") || Accepted("text/plain", "x.gif") || Accepted("image/gif", "x") {
		t.Error("accepted types or names")
	}
	for name, ext := range map[string]string{"a.JPG": ".JPG", "a.jpeg": ".jpeg", "a.tif": ".tif", "a.gif": ".png", "image": ".png", "x.png.txt": ".png"} {
		if got := InputExt(name); got != ext {
			t.Errorf("%s: %s, want %s", name, got, ext)
		}
	}
	for px, mp := range map[int64]int64{40_000_000: 40, 1_500_000: 2, 1_499_999: 1, 100_000_000: 100} {
		if got := Megapixels(px); got != mp {
			t.Errorf("%d: %d, want %d", px, got, mp)
		}
	}
}
