package epub

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// SubSection represents a top-level in-article section heading (normalized <h2>)
// extracted for the EPUB table of contents.
type SubSection struct {
	ID    string
	Title string
}

// ImageResolver resolves an external image URL to an internal EPUB relative path
// (e.g. "../images/img_1.png"). Returning ("", false) indicates the image could not
// be embedded and should be replaced with a placeholder.
type ImageResolver func(rawURL string) (relPath string, ok bool)

var (
	dropSubtreeTags = map[string]bool{
		"script":   true,
		"style":    true,
		"noscript": true,
		"iframe":   true,
		"object":   true,
		"embed":    true,
		"form":     true,
		"input":    true,
		"button":   true,
		"select":   true,
		"textarea": true,
		"svg":      true,
	}

	voidTags = map[string]bool{
		"br":  true,
		"hr":  true,
		"img": true,
		"col": true,
		"wbr": true,
	}

	allowedTags = map[string]bool{
		"p": true, "div": true, "span": true, "section": true, "article": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
		"blockquote": true, "pre": true, "code": true,
		"ul": true, "ol": true, "li": true, "dl": true, "dt": true, "dd": true,
		"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "th": true, "td": true, "caption": true, "colgroup": true, "col": true,
		"a": true, "strong": true, "b": true, "em": true, "i": true, "u": true, "s": true, "del": true, "ins": true, "sub": true, "sup": true, "mark": true, "small": true, "abbr": true, "cite": true, "q": true,
		"br": true, "hr": true, "img": true, "figure": true, "figcaption": true, "wbr": true,
	}
)

// SanitizeArticleHTML converts raw Geektime article HTML into strict XHTML body content,
// normalizes heading levels so the highest in-article heading becomes <h2>,
// injects anchor IDs on <h2> elements for TOC navigation, and resolves embedded images.
func SanitizeArticleHTML(rawHTML string, resolveImage ImageResolver) (string, []SubSection, error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return "", nil, err
	}

	body := findBodyNode(doc)
	if body == nil {
		return "", nil, nil
	}

	minHeading := findMinHeadingLevel(body)

	var sb strings.Builder
	var subSections []SubSection
	secCounter := 0

	var render func(n *html.Node)
	render = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			sb.WriteString(escapeXMLText(n.Data))
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			if dropSubtreeTags[tag] {
				return
			}
			if tag == "video" {
				sb.WriteString(`<p class="media-placeholder">[内嵌视频，请在原课程中观看]</p>`)
				return
			}
			if tag == "audio" {
				sb.WriteString(`<p class="media-placeholder">[内嵌音频，请在原课程中收听]</p>`)
				return
			}
			if tag == "img" {
				renderImage(n, resolveImage, &sb)
				return
			}

			// Heading normalization: newLevel = min(6, (oldLevel - minHeading) + 2)
			if lvl := headingLevel(tag); lvl > 0 {
				newLvl := lvl
				if minHeading > 0 {
					newLvl = (lvl - minHeading) + 2
					if newLvl < 2 {
						newLvl = 2
					}
					if newLvl > 6 {
						newLvl = 6
					}
				}
				outTag := fmt.Sprintf("h%d", newLvl)
				headingText := normalizeWhitespace(extractText(n))
				var secID string
				if newLvl == 2 && headingText != "" {
					secCounter++
					secID = fmt.Sprintf("sec-%d", secCounter)
					subSections = append(subSections, SubSection{
						ID:    secID,
						Title: headingText,
					})
				}
				sb.WriteByte('<')
				sb.WriteString(outTag)
				if secID != "" {
					sb.WriteString(` id="`)
					sb.WriteString(secID)
					sb.WriteByte('"')
				}
				sb.WriteByte('>')
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					render(c)
				}
				sb.WriteString("</")
				sb.WriteString(outTag)
				sb.WriteByte('>')
				return
			}

			if !allowedTags[tag] {
				// Unwrap unknown container tags while preserving their inner content
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					render(c)
				}
				return
			}

			sb.WriteByte('<')
			sb.WriteString(tag)
			writeSafeAttrs(tag, n.Attr, &sb)
			if voidTags[tag] {
				sb.WriteString("/>")
				return
			}
			sb.WriteByte('>')
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				render(c)
			}
			sb.WriteString("</")
			sb.WriteString(tag)
			sb.WriteByte('>')
		default:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				render(c)
			}
		}
	}

	for c := body.FirstChild; c != nil; c = c.NextSibling {
		render(c)
	}

	return sb.String(), subSections, nil
}

func renderImage(n *html.Node, resolveImage ImageResolver, sb *strings.Builder) {
	var rawSrc, alt string
	for _, a := range n.Attr {
		key := strings.ToLower(a.Key)
		switch key {
		case "src":
			if rawSrc == "" {
				rawSrc = strings.TrimSpace(a.Val)
			}
		case "data-savepage-src":
			if rawSrc == "" {
				rawSrc = strings.TrimSpace(a.Val)
			}
		case "alt":
			alt = normalizeWhitespace(a.Val)
		}
	}

	if rawSrc == "" || strings.HasPrefix(strings.ToLower(rawSrc), "data:") {
		return
	}

	if resolveImage != nil {
		if relPath, ok := resolveImage(rawSrc); ok && relPath != "" {
			sb.WriteString(`<img src="`)
			sb.WriteString(escapeXMLAttr(relPath))
			sb.WriteString(`" alt="`)
			sb.WriteString(escapeXMLAttr(alt))
			sb.WriteString(`"/>`)
			return
		}
	}

	if alt != "" {
		sb.WriteString(`<p class="media-placeholder">[图片加载失败: `)
		sb.WriteString(escapeXMLText(alt))
		sb.WriteString(`]</p>`)
	} else {
		sb.WriteString(`<p class="media-placeholder">[图片加载失败]</p>`)
	}
}

func writeSafeAttrs(tag string, attrs []html.Attribute, sb *strings.Builder) {
	for _, a := range attrs {
		key := strings.ToLower(a.Key)
		val := strings.TrimSpace(a.Val)
		if val == "" {
			continue
		}
		switch key {
		case "href":
			if tag == "a" && isSafeHref(val) {
				writeAttr(sb, "href", val)
			}
		case "title":
			writeAttr(sb, "title", val)
		case "colspan", "rowspan":
			if tag == "td" || tag == "th" {
				writeAttr(sb, key, val)
			}
		}
	}
}

func writeAttr(sb *strings.Builder, key, val string) {
	sb.WriteByte(' ')
	sb.WriteString(key)
	sb.WriteString(`="`)
	sb.WriteString(escapeXMLAttr(val))
	sb.WriteByte('"')
}

func isSafeHref(raw string) bool {
	if strings.HasPrefix(raw, "#") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https" || scheme == "mailto"
}

func findBodyNode(doc *html.Node) *html.Node {
	var body *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if body != nil {
			return
		}
		if n.Type == html.ElementNode && strings.ToLower(n.Data) == "body" {
			body = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return body
}

func findMinHeadingLevel(root *html.Node) int {
	minLvl := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if dropSubtreeTags[tag] {
				return
			}
			if lvl := headingLevel(tag); lvl > 0 {
				if normalizeWhitespace(extractText(n)) != "" {
					if minLvl == 0 || lvl < minLvl {
						minLvl = lvl
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return minLvl
}

func headingLevel(tag string) int {
	switch tag {
	case "h1":
		return 1
	case "h2":
		return 2
	case "h3":
		return 3
	case "h4":
		return 4
	case "h5":
		return 5
	case "h6":
		return 6
	default:
		return 0
	}
}

func extractText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

func normalizeWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sanitizeXMLString strips XML 1.0 illegal control characters while preserving \t, \n, \r.
func sanitizeXMLString(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return r
		}
		if r < 0x20 || r == 0x7f || r == unicode.ReplacementChar {
			if r == unicode.ReplacementChar {
				return r
			}
			return -1
		}
		return r
	}, s)
}

func escapeXMLText(s string) string {
	s = sanitizeXMLString(s)
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch r {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func escapeXMLAttr(s string) string {
	s = sanitizeXMLString(s)
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch r {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		case '"':
			sb.WriteString("&quot;")
		case '\'':
			sb.WriteString("&#39;")
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
