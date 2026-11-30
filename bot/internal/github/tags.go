package github

import (
	"fmt"
	"regexp"
	"strconv"
)

var semverRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// NextPatchTag is the next release tag: the highest vX.Y.Z tag with its patch number
// bumped (v0.15.1 → v0.15.2). Other tags (bot-v*, v1.0.0-rc1, …) are ignored, since they
// don't trigger the app's release build. With no release tag yet: v0.0.1.
func NextPatchTag(tags []string) string {
	var best [3]int
	found := false
	for _, t := range tags {
		m := semverRe.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		var v [3]int
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		if !found || v[0] > best[0] || (v[0] == best[0] && (v[1] > best[1] || (v[1] == best[1] && v[2] > best[2]))) {
			best, found = v, true
		}
	}
	if !found {
		return "v0.0.1"
	}
	return fmt.Sprintf("v%d.%d.%d", best[0], best[1], best[2]+1)
}
