package geosite

import (
	_ "embed"
	"strings"
	"sync"
)

//go:embed tags.txt
var rawTags string

var (
	once sync.Once
	tags []string
)

// List returns the embedded geosite tag catalog (categories first, then alphabetical)
// so the editor's GEOSITE picker works with zero database dependency.
func List() []string {
	once.Do(func() {
		lines := strings.Split(rawTags, "\n")
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			if s := strings.TrimSpace(line); s != "" {
				out = append(out, s)
			}
		}
		tags = out
	})
	cp := make([]string, len(tags))
	copy(cp, tags)
	return cp
}
