package epub

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeArticleHTML_HeadingNormalization(t *testing.T) {
	tests := []struct {
		name             string
		rawHTML          string
		wantContains     []string
		wantNotContains  []string
		wantSubSections  []SubSection
	}{
		{
			name:    "h1_h2_h3 shifts to h2_h3_h4",
			rawHTML: `<h1>第一节</h1><p>正文</p><h2>子节</h2><h3>更深</h3><h1>第二节</h1>`,
			wantContains: []string{
				`<h2 id="sec-1">第一节</h2>`,
				`<h3>子节</h3>`,
				`<h4>更深</h4>`,
				`<h2 id="sec-2">第二节</h2>`,
			},
			wantNotContains: []string{"<h1"},
			wantSubSections: []SubSection{
				{ID: "sec-1", Title: "第一节"},
				{ID: "sec-2", Title: "第二节"},
			},
		},
		{
			name:    "h3_h4 promotes to h2_h3",
			rawHTML: `<h3>核心原理</h3><p>内容</p><h4>实现细节</h4><h3>总结</h3>`,
			wantContains: []string{
				`<h2 id="sec-1">核心原理</h2>`,
				`<h3>实现细节</h3>`,
				`<h2 id="sec-2">总结</h2>`,
			},
			wantSubSections: []SubSection{
				{ID: "sec-1", Title: "核心原理"},
				{ID: "sec-2", Title: "总结"},
			},
		},
		{
			name:    "empty headings are excluded from TOC",
			rawHTML: `<h2>   </h2><h2>有效小节</h2>`,
			wantContains: []string{
				`<h2>   </h2>`,
				`<h2 id="sec-1">有效小节</h2>`,
			},
			wantSubSections: []SubSection{
				{ID: "sec-1", Title: "有效小节"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, secs, err := SanitizeArticleHTML(tt.rawHTML, nil)
			if err != nil {
				t.Fatalf("SanitizeArticleHTML error: %v", err)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("expected output to contain %q, got:\n%s", want, got)
				}
			}
			for _, notWant := range tt.wantNotContains {
				if strings.Contains(got, notWant) {
					t.Errorf("expected output NOT to contain %q, got:\n%s", notWant, got)
				}
			}
			if len(secs) != len(tt.wantSubSections) {
				t.Fatalf("got %d subsections, want %d: %+v", len(secs), len(tt.wantSubSections), secs)
			}
			for i := range secs {
				if secs[i] != tt.wantSubSections[i] {
					t.Errorf("subsection[%d] = %+v, want %+v", i, secs[i], tt.wantSubSections[i])
				}
			}
		})
	}
}

func TestSanitizeArticleHTML_XHTMLCleaning(t *testing.T) {
	raw := `<div style="color:#333;background:#fff" onclick="evil()">
		<script>alert(1)</script>
		<style>body{color:red}</style>
		<p>第一行<br>第二行</p>
		<hr>
		<video src="https://example.com/a.mp4"></video>
		<img src="https://example.com/ok.png" alt="示意图" style="width:999px">
		<img src="https://example.com/fail.png" alt="损坏图">
		<a href="https://example.com/doc" target="_blank">文档</a>
		<a href="javascript:alert(1)">危险链接</a>
	</div>`

	resolver := func(rawURL string) (string, bool) {
		if rawURL == "https://example.com/ok.png" {
			return "../images/img_1.png", true
		}
		return "", false
	}

	got, _, err := SanitizeArticleHTML(raw, resolver)
	if err != nil {
		t.Fatalf("SanitizeArticleHTML error: %v", err)
	}

	for _, want := range []string{
		`<br/>`,
		`<hr/>`,
		`<p class="media-placeholder">[内嵌视频，请在原课程中观看]</p>`,
		`<img src="../images/img_1.png" alt="示意图"/>`,
		`<p class="media-placeholder">[图片加载失败: 损坏图]</p>`,
		`<a href="https://example.com/doc">文档</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, got)
		}
	}

	for _, forbidden := range []string{"<script", "<style", "onclick=", "style=", "javascript:"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("expected output NOT to contain %q, got:\n%s", forbidden, got)
		}
	}
}

func TestBuilder_BuildThreeLevelEPUB(t *testing.T) {
	tmpDir := t.TempDir()
	outPath := filepath.Join(tmpDir, "test-course.epub")

	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	fetchCount := map[string]int{}
	mockFetcher := func(_ context.Context, imgURL string) ([]byte, string, error) {
		fetchCount[imgURL]++
		if strings.Contains(imgURL, "broken") {
			return nil, "", errors.New("404 not found")
		}
		return pngBytes, "image/png", nil
	}

	meta := BookMeta{
		Identifier:  "urn:geektime:course:1001",
		Title:       "分布式系统实战",
		Subtitle:    "从原理到落地",
		Author:      "张三",
		Description: "一本好专栏",
		CoverURL:    "https://static001.geekbang.org/cover.png",
	}
	chapters := []Chapter{
		{ID: "ch1", Title: "第一章 基础篇"},
		{ID: "ch2", Title: "第二章 进阶篇"},
	}
	articles := []ArticleInput{
		{
			ID:        1,
			ChapterID: "",
			Title:     "开篇词 | 为什么要学分布式",
			HTML:      `<h2>课程导读</h2><p>欢迎</p><img src="https://static001.geekbang.org/shared.png"/>`,
		},
		{
			ID:        2,
			ChapterID: "ch1",
			Title:     "01 | CAP 定理",
			HTML:      `<h1>背景</h1><p>正文 &amp; 符号</p><h2>权衡</h2><img src="https://static001.geekbang.org/shared.png"/>`,
		},
		{
			ID:        3,
			ChapterID: "ch2",
			Title:     "02 | Raft 共识算法",
			HTML:      `<h3>选主</h3><p>内容</p><h3>日志复制</h3><img src="https://static001.geekbang.org/broken.png" alt="架构图"/>`,
		},
	}

	if err := NewBuilder().WithImageFetcher(mockFetcher).Build(context.Background(), meta, chapters, articles, outPath); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// Shared image URL must be fetched only once (deduplicated)
	if fetchCount["https://static001.geekbang.org/shared.png"] != 1 {
		t.Errorf("expected shared image to be fetched once, got %d", fetchCount["https://static001.geekbang.org/shared.png"])
	}

	zr, err := zip.OpenReader(outPath)
	if err != nil {
		t.Fatalf("failed to open epub zip: %v", err)
	}
	defer func() {
		_ = zr.Close()
	}()

	if len(zr.File) == 0 {
		t.Fatalf("epub zip is empty")
	}

	// First entry must be uncompressed mimetype
	first := zr.File[0]
	if first.Name != "mimetype" {
		t.Fatalf("first zip entry = %q, want mimetype", first.Name)
	}
	if first.Method != zip.Store {
		t.Fatalf("mimetype compression method = %d, want zip.Store (%d)", first.Method, zip.Store)
	}
	if got := readZipEntry(t, first); got != "application/epub+zip" {
		t.Fatalf("mimetype content = %q, want application/epub+zip", got)
	}

	files := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		content := readZipEntry(t, f)
		files[f.Name] = content

		// Validate strict XML well-formedness for every XML/XHTML/OPF/NCX file
		if strings.HasSuffix(f.Name, ".xml") ||
			strings.HasSuffix(f.Name, ".opf") ||
			strings.HasSuffix(f.Name, ".ncx") ||
			strings.HasSuffix(f.Name, ".xhtml") {
			if err := validateXML(content); err != nil {
				t.Errorf("file %s is not valid XML: %v\ncontent:\n%s", f.Name, err, content)
			}
		}
	}

	// Verify 3-level NCX depth and structure
	ncx := files["OEBPS/toc.ncx"]
	for _, want := range []string{
		`<meta name="dtb:depth" content="3"/>`,
		`<text>开篇词 | 为什么要学分布式</text>`,
		`<text>第一章 基础篇</text>`,
		`<text>01 | CAP 定理</text>`,
		`<text>背景</text>`,
		`src="text/article_002.xhtml#sec-1"`,
		`<text>第二章 进阶篇</text>`,
		`<text>02 | Raft 共识算法</text>`,
		`<text>选主</text>`,
		`<text>日志复制</text>`,
	} {
		if !strings.Contains(ncx, want) {
			t.Errorf("toc.ncx missing %q\nncx:\n%s", want, ncx)
		}
	}

	// Verify OPF contains both EPUB 2 cover meta and EPUB 3 cover-image property
	opf := files["OEBPS/content.opf"]
	for _, want := range []string{
		`<meta name="cover" content="cover-image"/>`,
		`properties="cover-image"`,
		`<reference type="cover"`,
	} {
		if !strings.Contains(opf, want) {
			t.Errorf("content.opf missing %q\nopf:\n%s", want, opf)
		}
	}
}

func TestBuilder_BuildTwoLevelFallback(t *testing.T) {
	tmpDir := t.TempDir()
	outPath := filepath.Join(tmpDir, "flat.epub")

	meta := BookMeta{Title: "无分章专栏"}
	articles := []ArticleInput{
		{ID: 1, Title: "第一篇", HTML: `<h2>小节 A</h2><p>内容</p>`},
	}

	if err := NewBuilder().Build(context.Background(), meta, nil, articles, outPath); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	zr, err := zip.OpenReader(outPath)
	if err != nil {
		t.Fatalf("open zip failed: %v", err)
	}
	defer func() {
		_ = zr.Close()
	}()

	var ncx string
	for _, f := range zr.File {
		if f.Name == "OEBPS/toc.ncx" {
			ncx = readZipEntry(t, f)
		}
	}
	if !strings.Contains(ncx, `<meta name="dtb:depth" content="2"/>`) {
		t.Errorf("expected dtb:depth=2 for flat course, got:\n%s", ncx)
	}
}

func readZipEntry(t *testing.T, f *zip.File) string {
	t.Helper()
	rc, err := f.Open()
	if err != nil {
		t.Fatalf("open zip entry %s: %v", f.Name, err)
	}
	defer func() {
		_ = rc.Close()
	}()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read zip entry %s: %v", f.Name, err)
	}
	return string(b)
}

func validateXML(content string) error {
	dec := xml.NewDecoder(bytes.NewBufferString(content))
	for {
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
