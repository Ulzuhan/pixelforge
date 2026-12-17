package httpapi

import (
	"testing"

	"github.com/Ulzuhan/pixelforge/internal/upload"
)

func TestRemoveBGDefaultAndExplicitModels(t *testing.T) {
	for _, tc := range []struct{ model, want string }{{"", "u2net"}, {"u2netp", "u2netp"}, {"silueta", "silueta"}} {
		f := &upload.Form{Fields: map[string]string{"model": tc.model}}
		args, err := removebgOptions(f)
		if err != "" || len(args) != 2 || args[0] != "--model" || args[1] != tc.want {
			t.Errorf("model %q: %v, %s", tc.model, args, err)
		}
	}
}
