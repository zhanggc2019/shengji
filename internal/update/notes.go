package update

import (
	"embed"
	"regexp"
	"slices"
	"strings"

	"github.com/zhanggc2019/shengji/internal/buildinfo"
)

//go:embed notes/*.md
var bundledNotes embed.FS

var (
	noteBullet = regexp.MustCompile(`^(?:[-*+]\s+|•\s*|\d+[.)、]\s*)`)
	noteLink   = regexp.MustCompile(`\[([^]]+)\]\([^)]+\)`)
	noteURL    = regexp.MustCompile(`(?i)(?:\s+by @\S+ in )?https?://\S+`)
	noteMarkup = strings.NewReplacer("**", "", "__", "", "`", "")
)

// BundledNotes returns highlights for an exact version, even without network access.
func BundledNotes(version string) []string {
	data, _ := bundledNotes.ReadFile("notes/v" + version + ".md")
	return highlights(string(data))
}

// releaseNotes uses the published text first, falling back only for known official releases.
func releaseNotes(repository, version, body string) []string {
	notes := highlights(body)
	if len(notes) == 0 && "https://github.com/"+repository == buildinfo.ProjectURL {
		return BundledNotes(version)
	}
	return notes
}

// highlights keeps up to three distinct, plain-text changes and ignores GitHub comparison links.
func highlights(body string) []string {
	var items, lines []string
	fenced := false
	for raw := range strings.Lines(body) {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "<") ||
			strings.HasPrefix(line, "!") || strings.HasPrefix(line, ">") {
			continue
		}
		text := noteBullet.ReplaceAllString(line, "")
		bullet := text != line
		text = noteLink.ReplaceAllString(text, "$1")
		text = noteURL.ReplaceAllString(text, "")
		text = strings.TrimSpace(noteMarkup.Replace(text))
		if text == "" || strings.HasPrefix(strings.ToLower(text), "full changelog") ||
			strings.HasSuffix(text, "：") || strings.HasSuffix(text, ":") || text == "---" {
			continue
		}
		if chars := []rune(text); len(chars) > 42 {
			text = string(chars[:41]) + "…"
		}
		if bullet {
			if !slices.Contains(items, text) {
				items = append(items, text)
			}
			if len(items) == 3 {
				break
			}
		} else if len(lines) < 3 && !slices.Contains(lines, text) {
			lines = append(lines, text)
		}
	}
	if len(items) > 0 {
		return items
	}
	return lines
}
