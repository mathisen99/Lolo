// The repository and build revision identify the public counterpart of a snapshot.
package selfsource

import (
	"runtime/debug"
	"strconv"
	"strings"
)

const repository = "https://github.com/mathisen99/Lolo"

// Archive builds can supply the full published commit with the Go linker's -X flag.
var archiveRevision string

func committedRevision(settings []debug.BuildSetting) string {
	var revision, vcs, modified string
	for _, setting := range settings {
		switch setting.Key {
		case "vcs":
			vcs = setting.Value
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value
		}
	}
	if vcs == "" && revision == "" && modified == "" {
		revision = archiveRevision
	} else if vcs != "git" || modified != "false" {
		return ""
	}
	if len(revision) != 40 || strings.Trim(revision, "0123456789abcdef") != "" {
		return ""
	}
	return revision
}

var revision = func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return committedRevision(info.Settings)
}()

// path comes from the reviewed manifest. Only the lines actually returned can be cited.
func permalink(path string, first, last int) string {
	if revision == "" || first < 1 || last < first {
		return ""
	}
	link := repository + "/blob/" + revision + "/" + path + "#L" + strconv.Itoa(first)
	if last != first {
		link += "-L" + strconv.Itoa(last)
	}
	return link
}
