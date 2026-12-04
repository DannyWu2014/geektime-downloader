package epub

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nicoxiang/geektime-downloader/internal/pkg/logger"
)

// EPUBExtension is the file extension for EPUB books.
const EPUBExtension = ".epub"

// BookMeta describes the book-level metadata written into content.opf and titlepage.xhtml.
type BookMeta struct {
	Identifier  string
	Title       string
	Subtitle    string
	Author      string
	Description string
	CoverURL    string
	Language    string
	Publisher   string
}

// Chapter represents an optional top-level chapter grouping (L1 in 3-level TOC).
type Chapter struct {
	ID    string
	Title string
}

// ArticleInput holds a single article's metadata and raw HTML content.
type ArticleInput struct {
	ID        int
	ChapterID string
	Title     string
	HTML      string
}

// TOCNode represents a hierarchical entry in both toc.ncx and nav.xhtml.
type TOCNode struct {
	Title    string
	Href     string // relative to OEBPS/, e.g. "text/article_001.xhtml" or "text/article_001.xhtml#sec-1"
	Children []*TOCNode
}

type manifestItem struct {
	ID         string
	Href       string // relative to OEBPS/
	MediaType  string
	Properties string
}

type zipEntry struct {
	Path string // full path inside zip, e.g. "OEBPS/text/article_001.xhtml"
	Data []byte
}

type embeddedImage struct {
	ID        string
	FileName  string // e.g. "img_1.png"
	MediaType string
	Data      []byte
}

// Builder assembles an EPUB archive from Geektime course metadata and articles.
type Builder struct {
	imageFetcher ImageFetcher
}

// NewBuilder creates a Builder with the default HTTP image fetcher.
func NewBuilder() *Builder {
	return &Builder{
		imageFetcher: DefaultImageFetcher,
	}
}

// WithImageFetcher overrides the image fetcher (useful for tests).
func (b *Builder) WithImageFetcher(fetcher ImageFetcher) *Builder {
	if fetcher != nil {
		b.imageFetcher = fetcher
	}
	return b
}

// Build writes an EPUB file to outputPath.
func (b *Builder) Build(
	ctx context.Context,
	meta BookMeta,
	chapters []Chapter,
	articles []ArticleInput,
	outputPath string,
) error {
	if meta.Title == "" {
		meta.Title = "未命名电子书"
	}
	if meta.Author == "" {
		meta.Author = "极客时间"
	}
	if meta.Language == "" {
		meta.Language = "zh-CN"
	}
	if meta.Publisher == "" {
		meta.Publisher = "极客时间"
	}
	if meta.Identifier == "" {
		meta.Identifier = fmt.Sprintf("urn:geektime:book:%d", time.Now().UnixNano())
	}

	var (
		manifest   []manifestItem
		spineIDs   []string
		entries    []zipEntry
		tocNodes   []*TOCNode
		imageCache = make(map[string]*embeddedImage)
		imgSeq     = 0
	)

	// Stylesheet
	manifest = append(manifest, manifestItem{
		ID:        "style-main",
		Href:      "styles/main.css",
		MediaType: "text/css",
	})
	entries = append(entries, zipEntry{
		Path: "OEBPS/styles/main.css",
		Data: []byte(mainCSS),
	})

	// Optional cover image & cover page
	var coverImageID string
	if meta.CoverURL != "" {
		if data, ct, err := b.imageFetcher(ctx, meta.CoverURL); err != nil {
			logger.Warnf("Failed to download EPUB cover image %s: %v", meta.CoverURL, err)
		} else if len(data) > 0 {
			mt, ext := detectImageMediaType(meta.CoverURL, ct, data)
			coverFile := "cover" + ext
			coverImageID = "cover-image"
			manifest = append(manifest, manifestItem{
				ID:         coverImageID,
				Href:       "images/" + coverFile,
				MediaType:  mt,
				Properties: "cover-image",
			})
			entries = append(entries, zipEntry{
				Path: "OEBPS/images/" + coverFile,
				Data: data,
			})

			coverXHTML := renderCoverPage(meta.Title, "../images/"+coverFile)
			manifest = append(manifest, manifestItem{
				ID:        "page-cover",
				Href:      "text/cover.xhtml",
				MediaType: "application/xhtml+xml",
			})
			spineIDs = append(spineIDs, "page-cover")
			entries = append(entries, zipEntry{
				Path: "OEBPS/text/cover.xhtml",
				Data: []byte(coverXHTML),
			})
		}
	}

	// Title page
	titleXHTML := renderTitlePage(meta)
	manifest = append(manifest, manifestItem{
		ID:        "page-title",
		Href:      "text/titlepage.xhtml",
		MediaType: "application/xhtml+xml",
	})
	spineIDs = append(spineIDs, "page-title")
	entries = append(entries, zipEntry{
		Path: "OEBPS/text/titlepage.xhtml",
		Data: []byte(titleXHTML),
	})

	// Image resolver shared across all articles for deduplication
	resolveImage := func(rawURL string) (string, bool) {
		if cached, ok := imageCache[rawURL]; ok {
			if cached == nil {
				return "", false
			}
			return "../images/" + cached.FileName, true
		}

		data, ct, err := b.imageFetcher(ctx, rawURL)
		if err != nil || len(data) == 0 {
			if err != nil {
				logger.Warnf("Failed to download EPUB image %s: %v", rawURL, err)
			}
			imageCache[rawURL] = nil
			return "", false
		}

		imgSeq++
		mt, ext := detectImageMediaType(rawURL, ct, data)
		img := &embeddedImage{
			ID:        fmt.Sprintf("img-%d", imgSeq),
			FileName:  fmt.Sprintf("img_%d%s", imgSeq, ext),
			MediaType: mt,
			Data:      data,
		}
		imageCache[rawURL] = img
		manifest = append(manifest, manifestItem{
			ID:        img.ID,
			Href:      "images/" + img.FileName,
			MediaType: img.MediaType,
		})
		entries = append(entries, zipEntry{
			Path: "OEBPS/images/" + img.FileName,
			Data: img.Data,
		})
		return "../images/" + img.FileName, true
	}

	// Determine whether 3-level chapter grouping applies
	chapterTitles := make(map[string]string, len(chapters))
	for _, ch := range chapters {
		if ch.ID != "" && ch.Title != "" {
			chapterTitles[ch.ID] = ch.Title
		}
	}

	hasValidChapters := false
	for _, art := range articles {
		if art.ChapterID != "" {
			if _, ok := chapterTitles[art.ChapterID]; ok {
				hasValidChapters = true
				break
			}
		}
	}

	// Group articles while preserving reading order so spine and TOC match 1:1
	type renderedArticle struct {
		itemID string
		href   string
		node   *TOCNode
		entry  zipEntry
	}
	type partGroup struct {
		chapterID string
		title     string
		itemID    string
		href      string
		tocNode   *TOCNode
		entry     zipEntry
		articles  []renderedArticle
	}

	var (
		groups     []*partGroup
		groupByCh  = make(map[string]*partGroup)
		partSeq    = 0
		articleSeq = 0
	)

	for _, art := range articles {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		articleSeq++
		bodyXHTML, subSections, err := SanitizeArticleHTML(art.HTML, resolveImage)
		if err != nil {
			return fmt.Errorf("sanitize article %q: %w", art.Title, err)
		}

		artID := fmt.Sprintf("article-%03d", articleSeq)
		artHref := fmt.Sprintf("text/article_%03d.xhtml", articleSeq)
		artXHTML := renderArticlePage(art.Title, bodyXHTML)

		artNode := &TOCNode{
			Title: art.Title,
			Href:  artHref,
		}
		for _, sec := range subSections {
			artNode.Children = append(artNode.Children, &TOCNode{
				Title: sec.Title,
				Href:  artHref + "#" + sec.ID,
			})
		}

		ra := renderedArticle{
			itemID: artID,
			href:   artHref,
			node:   artNode,
			entry: zipEntry{
				Path: "OEBPS/" + artHref,
				Data: []byte(artXHTML),
			},
		}

		if hasValidChapters {
			if chTitle, ok := chapterTitles[art.ChapterID]; ok {
				grp, exists := groupByCh[art.ChapterID]
				if !exists {
					partSeq++
					pID := fmt.Sprintf("part-%03d", partSeq)
					pHref := fmt.Sprintf("text/part_%03d.xhtml", partSeq)
					grp = &partGroup{
						chapterID: art.ChapterID,
						title:     chTitle,
						itemID:    pID,
						href:      pHref,
						tocNode: &TOCNode{
							Title: chTitle,
							Href:  pHref,
						},
						entry: zipEntry{
							Path: "OEBPS/" + pHref,
							Data: []byte(renderPartPage(chTitle)),
						},
					}
					groupByCh[art.ChapterID] = grp
					groups = append(groups, grp)
				}
				grp.articles = append(grp.articles, ra)
				grp.tocNode.Children = append(grp.tocNode.Children, artNode)
				continue
			}
		}

		// Ungrouped article (either no chapter grouping or article has no matching chapter_id)
		groups = append(groups, &partGroup{
			articles: []renderedArticle{ra},
		})
	}

	// Emit spine, manifest, entries, and tocNodes in group order
	for _, grp := range groups {
		if grp.tocNode != nil {
			manifest = append(manifest, manifestItem{
				ID:        grp.itemID,
				Href:      grp.href,
				MediaType: "application/xhtml+xml",
			})
			spineIDs = append(spineIDs, grp.itemID)
			entries = append(entries, grp.entry)
			tocNodes = append(tocNodes, grp.tocNode)
		}
		for _, ra := range grp.articles {
			manifest = append(manifest, manifestItem{
				ID:        ra.itemID,
				Href:      ra.href,
				MediaType: "application/xhtml+xml",
			})
			spineIDs = append(spineIDs, ra.itemID)
			entries = append(entries, ra.entry)
			if grp.tocNode == nil {
				tocNodes = append(tocNodes, ra.node)
			}
		}
	}

	// Navigation documents (EPUB 2 NCX + EPUB 3 NAV)
	manifest = append(manifest,
		manifestItem{
			ID:        "ncx",
			Href:      "toc.ncx",
			MediaType: "application/x-dtbncx+xml",
		},
		manifestItem{
			ID:         "nav",
			Href:       "nav.xhtml",
			MediaType:  "application/xhtml+xml",
			Properties: "nav",
		},
	)

	ncxData := renderNCX(meta, tocNodes)
	navData := renderNavXHTML(meta.Title, tocNodes)
	opfData := renderOPF(meta, coverImageID, manifest, spineIDs)

	entries = append(entries,
		zipEntry{Path: "OEBPS/toc.ncx", Data: []byte(ncxData)},
		zipEntry{Path: "OEBPS/nav.xhtml", Data: []byte(navData)},
		zipEntry{Path: "OEBPS/content.opf", Data: []byte(opfData)},
		zipEntry{Path: "META-INF/container.xml", Data: []byte(containerXML)},
	)

	if err := os.MkdirAll(filepath.Dir(outputPath), os.ModePerm); err != nil {
		return err
	}

	return writeEPUBZip(outputPath, entries)
}

func writeEPUBZip(outputPath string, entries []zipEntry) error {
	f, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
	}()

	zw := zip.NewWriter(f)

	// Per EPUB spec, mimetype MUST be the first entry and stored uncompressed.
	mimeHeader := &zip.FileHeader{
		Name:   "mimetype",
		Method: zip.Store,
	}
	mw, err := zw.CreateHeader(mimeHeader)
	if err != nil {
		_ = zw.Close()
		return err
	}
	if _, err := mw.Write([]byte("application/epub+zip")); err != nil {
		_ = zw.Close()
		return err
	}

	for _, e := range entries {
		w, err := zw.Create(e.Path)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := w.Write(e.Data); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
}

const containerXML = `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>
`

func renderCoverPage(title, imgSrc string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head>
  <meta charset="UTF-8"/>
  <title>%s</title>
  <link rel="stylesheet" type="text/css" href="../styles/main.css"/>
</head>
<body class="cover-page">
  <img src="%s" alt="%s"/>
</body>
</html>
`, escapeXMLText(title), escapeXMLAttr(imgSrc), escapeXMLAttr(title))
}

func renderTitlePage(meta BookMeta) string {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head>
  <meta charset="UTF-8"/>
  <title>`)
	sb.WriteString(escapeXMLText(meta.Title))
	sb.WriteString(`</title>
  <link rel="stylesheet" type="text/css" href="../styles/main.css"/>
</head>
<body class="title-page">
  <h1 class="book-title">`)
	sb.WriteString(escapeXMLText(meta.Title))
	sb.WriteString("</h1>\n")

	if meta.Subtitle != "" {
		sb.WriteString(`  <p class="book-subtitle">`)
		sb.WriteString(escapeXMLText(meta.Subtitle))
		sb.WriteString("</p>\n")
	}
	if meta.Author != "" {
		sb.WriteString(`  <p class="book-author">`)
		sb.WriteString(escapeXMLText(meta.Author))
		sb.WriteString("</p>\n")
	}
	if meta.Description != "" && meta.Description != meta.Subtitle {
		sb.WriteString(`  <p class="book-intro">`)
		sb.WriteString(escapeXMLText(meta.Description))
		sb.WriteString("</p>\n")
	}
	sb.WriteString("</body>\n</html>\n")
	return sb.String()
}

func renderPartPage(partTitle string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head>
  <meta charset="UTF-8"/>
  <title>%s</title>
  <link rel="stylesheet" type="text/css" href="../styles/main.css"/>
</head>
<body class="part-page">
  <h1 class="part-title">%s</h1>
</body>
</html>
`, escapeXMLText(partTitle), escapeXMLText(partTitle))
}

func renderArticlePage(articleTitle, bodyXHTML string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head>
  <meta charset="UTF-8"/>
  <title>%s</title>
  <link rel="stylesheet" type="text/css" href="../styles/main.css"/>
</head>
<body>
  <h1 class="article-title">%s</h1>
  %s
</body>
</html>
`, escapeXMLText(articleTitle), escapeXMLText(articleTitle), bodyXHTML)
}

func renderOPF(meta BookMeta, coverImageID string, manifest []manifestItem, spineIDs []string) string {
	var sb strings.Builder
	modified := time.Now().UTC().Format("2006-01-02T15:04:05Z")

	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="BookId" xml:lang="zh-CN">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
`)
	sb.WriteString(fmt.Sprintf("    <dc:identifier id=\"BookId\">%s</dc:identifier>\n", escapeXMLText(meta.Identifier)))
	sb.WriteString(fmt.Sprintf("    <dc:title>%s</dc:title>\n", escapeXMLText(meta.Title)))
	sb.WriteString(fmt.Sprintf("    <dc:creator>%s</dc:creator>\n", escapeXMLText(meta.Author)))
	sb.WriteString(fmt.Sprintf("    <dc:language>%s</dc:language>\n", escapeXMLText(meta.Language)))
	sb.WriteString(fmt.Sprintf("    <dc:publisher>%s</dc:publisher>\n", escapeXMLText(meta.Publisher)))
	if meta.Description != "" {
		sb.WriteString(fmt.Sprintf("    <dc:description>%s</dc:description>\n", escapeXMLText(meta.Description)))
	}
	sb.WriteString(fmt.Sprintf("    <meta property=\"dcterms:modified\">%s</meta>\n", modified))
	if coverImageID != "" {
		sb.WriteString(fmt.Sprintf("    <meta name=\"cover\" content=\"%s\"/>\n", escapeXMLAttr(coverImageID)))
	}
	sb.WriteString("  </metadata>\n  <manifest>\n")
	for _, item := range manifest {
		if item.Properties != "" {
			sb.WriteString(fmt.Sprintf("    <item id=\"%s\" href=\"%s\" media-type=\"%s\" properties=\"%s\"/>\n",
				escapeXMLAttr(item.ID), escapeXMLAttr(item.Href), escapeXMLAttr(item.MediaType), escapeXMLAttr(item.Properties)))
		} else {
			sb.WriteString(fmt.Sprintf("    <item id=\"%s\" href=\"%s\" media-type=\"%s\"/>\n",
				escapeXMLAttr(item.ID), escapeXMLAttr(item.Href), escapeXMLAttr(item.MediaType)))
		}
	}
	sb.WriteString("  </manifest>\n  <spine toc=\"ncx\">\n")
	for _, id := range spineIDs {
		sb.WriteString(fmt.Sprintf("    <itemref idref=\"%s\"/>\n", escapeXMLAttr(id)))
	}
	sb.WriteString("  </spine>\n")
	if coverImageID != "" {
		sb.WriteString("  <guide>\n    <reference type=\"cover\" title=\"封面\" href=\"text/cover.xhtml\"/>\n  </guide>\n")
	}
	sb.WriteString("</package>\n")
	return sb.String()
}

func renderNCX(meta BookMeta, nodes []*TOCNode) string {
	depth := maxTOCDepth(nodes)
	if depth < 1 {
		depth = 1
	}

	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
  <head>
`)
	sb.WriteString(fmt.Sprintf("    <meta name=\"dtb:uid\" content=\"%s\"/>\n", escapeXMLAttr(meta.Identifier)))
	sb.WriteString(fmt.Sprintf("    <meta name=\"dtb:depth\" content=\"%d\"/>\n", depth))
	sb.WriteString("    <meta name=\"dtb:totalPageCount\" content=\"0\"/>\n")
	sb.WriteString("    <meta name=\"dtb:maxPageNumber\" content=\"0\"/>\n")
	sb.WriteString("  </head>\n")
	sb.WriteString(fmt.Sprintf("  <docTitle><text>%s</text></docTitle>\n", escapeXMLText(meta.Title)))
	sb.WriteString("  <navMap>\n")

	playOrder := 0
	var writeNavPoints func(list []*TOCNode, indent string)
	writeNavPoints = func(list []*TOCNode, indent string) {
		for _, node := range list {
			playOrder++
			sb.WriteString(fmt.Sprintf("%s<navPoint id=\"navPoint-%d\" playOrder=\"%d\">\n", indent, playOrder, playOrder))
			sb.WriteString(fmt.Sprintf("%s  <navLabel><text>%s</text></navLabel>\n", indent, escapeXMLText(node.Title)))
			sb.WriteString(fmt.Sprintf("%s  <content src=\"%s\"/>\n", indent, escapeXMLAttr(node.Href)))
			if len(node.Children) > 0 {
				writeNavPoints(node.Children, indent+"  ")
			}
			sb.WriteString(fmt.Sprintf("%s</navPoint>\n", indent))
		}
	}
	writeNavPoints(nodes, "    ")

	sb.WriteString("  </navMap>\n</ncx>\n")
	return sb.String()
}

func renderNavXHTML(title string, nodes []*TOCNode) string {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="zh-CN">
<head>
  <meta charset="UTF-8"/>
  <title>目录 - `)
	sb.WriteString(escapeXMLText(title))
	sb.WriteString(`</title>
  <link rel="stylesheet" type="text/css" href="styles/main.css"/>
</head>
<body>
  <nav epub:type="toc" id="toc">
    <h1>目录</h1>
`)
	writeNavList(&sb, nodes, "    ")
	sb.WriteString("  </nav>\n</body>\n</html>\n")
	return sb.String()
}

func writeNavList(sb *strings.Builder, nodes []*TOCNode, indent string) {
	if len(nodes) == 0 {
		return
	}
	sb.WriteString(indent + "<ol>\n")
	for _, node := range nodes {
		sb.WriteString(fmt.Sprintf("%s  <li>\n%s    <a href=\"%s\">%s</a>\n",
			indent, indent, escapeXMLAttr(node.Href), escapeXMLText(node.Title)))
		if len(node.Children) > 0 {
			writeNavList(sb, node.Children, indent+"    ")
		}
		sb.WriteString(indent + "  </li>\n")
	}
	sb.WriteString(indent + "</ol>\n")
}

func maxTOCDepth(nodes []*TOCNode) int {
	maxD := 0
	for _, n := range nodes {
		d := 1 + maxTOCDepth(n.Children)
		if d > maxD {
			maxD = d
		}
	}
	return maxD
}
