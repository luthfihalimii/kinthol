//go:build dev

package ethol

import (
	"strings"
	"testing"
)

func TestRedactDevURL(t *testing.T) {
	for _, raw := range []string{"https://api.telegram.org/bot123:PRIVATE/getUpdates?offset=1", "https://user:PRIVATE@host/path?ticket=PRIVATE", "invalid%PRIVATE"} {
		if strings.Contains(redactDevURL(raw), "PRIVATE") {
			t.Fatal("secret in log URL")
		}
	}
}
