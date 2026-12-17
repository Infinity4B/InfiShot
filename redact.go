package main

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Infinity4B/infishot/internal/ocr"
	"github.com/egoist/mygo/ui"
)

// Half-open rune indices, matching glyphBoxes even after CJK or emoji.
type textSpanMatch struct{ start, end int }

var sensitiveRules = []struct {
	pattern *regexp.Regexp
	valid   func(string) bool
}{
	{regexp.MustCompile(`\b(?:(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-zA-Z0-9_-]{16,}|(?:AKIA|ASIA)[A-Z0-9]{16})\b`), nil},
	{regexp.MustCompile(`[A-Za-z0-9_%+.-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}\b`), nil},
	{regexp.MustCompile(`(?:(?:\+86|\b86)[ -]?|\b)1[3-9]\d[ -]?\d{4}[ -]?\d{4}\b`), nil},
	{regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`), validIP},
	{regexp.MustCompile(`(?i)[0-9a-f]*:[0-9a-f]*:[0-9a-f:]*(?:\.\d{1,3}){0,3}`), validIP},
	{regexp.MustCompile(`\b[1-9]\d{16}[\dXx]\b`), validIdentity},
	{regexp.MustCompile(`\b[1-9](?:[ -]?\d){12,18}\b`), validCard},
}

func validIP(s string) bool { _, err := netip.ParseAddr(s); return err == nil }

func validIdentity(s string) bool {
	sum := 0
	for i, w := range [...]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2} {
		sum += int(s[i]-'0') * w
	}
	return "10X98765432"[sum%11] == strings.ToUpper(s)[17]
}

func validCard(s string) bool {
	digits := strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "-", "")
	// Do not accept a bad identity checksum as a valid card by chance.
	if len(digits) == 18 && (digits[6:8] == "19" || digits[6:8] == "20") && digits[10:12] >= "01" && digits[10:12] <= "12" && digits[12:14] >= "01" && digits[12:14] <= "31" {
		return false
	}
	sum := 0
	for i := range len(digits) {
		d := int(digits[len(digits)-1-i] - '0')
		if i%2 == 1 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

func findSensitiveSpans(text string) []textSpanMatch {
	var hits []textSpanMatch
	for _, rule := range sensitiveRules {
		for _, pair := range rule.pattern.FindAllStringIndex(text, -1) {
			a, b := pair[0], pair[1]
			// A label such as "IP:2001:db8::1" contributes a leading colon.
			if text[a] == ':' && !strings.HasPrefix(text[a:b], "::") {
				a++
			}
			if rule.valid != nil && !rule.valid(text[a:b]) {
				continue
			}
			hits = append(hits, textSpanMatch{a, b})
		}
	}
	slices.SortFunc(hits, func(a, b textSpanMatch) int { return a.start - b.start })
	// Merge overlapping detections, then convert byte offsets in one pass.
	var merged []textSpanMatch
	for _, hit := range hits {
		if n := len(merged); n > 0 && merged[n-1].end > hit.start {
			merged[n-1].end = max(merged[n-1].end, hit.end)
		} else {
			merged = append(merged, hit)
		}
	}
	pos, count := 0, 0
	for i, m := range merged {
		a := count + utf8.RuneCountInString(text[pos:m.start])
		count = a + utf8.RuneCountInString(text[m.start:m.end])
		merged[i] = textSpanMatch{a, count}
		pos = m.end
	}
	return merged
}

func (c *annotationCanvas) redact(result ocr.Result, sel rect, kind tool, level int) int {
	before := len(c.shapes)
	for _, line := range result.Lines {
		matches := findSensitiveSpans(line.Text)
		if len(matches) == 0 {
			continue
		}
		boxes := glyphBoxes(line, []rune(line.Text))
		for _, m := range matches {
			first, last := boxes[m.start], boxes[m.end-1]
			r := rect{
				X: sel.X + float32(first.X)*sel.W,
				Y: sel.Y + float32(line.Box.Y)*sel.H,
				W: float32(last.X+last.W-first.X) * sel.W,
				H: float32(line.Box.H) * sel.H,
			}
			r = r.pad(2).intersect(sel)
			if r.empty() {
				continue
			}
			s := c.newShape(kind)
			s.size = sizes[kind][level]
			if kind == toolBlur {
				s.blurRadius = s.size
			}
			s.pts = []ui.Point{{X: r.X, Y: r.Y}, {X: r.right(), Y: r.bottom()}}
			c.shapes = append(c.shapes, s)
		}
	}
	if len(c.shapes) > before {
		c.stack.push(c.shapes)
	}
	return len(c.shapes) - before
}
