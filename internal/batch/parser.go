package batch

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/nicoxiang/geektime-downloader/internal/ui"
)

// ProductKind identifies how a batch item should be fetched and downloaded.
type ProductKind string

const (
	KindColumn     ProductKind = "column"     // 普通课程(文本专栏/视频课)/公开课/其他，通过 CourseInfo 自动区分文本与视频
	KindDaily      ProductKind = "daily"      // 每日一课
	KindQCon       ProductKind = "qcon"       // 大厂案例
	KindUniversity ProductKind = "university" // 训练营
	KindEnterprise ProductKind = "enterprise" // 企业版训练营
)

// Item represents a single parsed course entry from a batch file.
type Item struct {
	LineNumber int
	Raw        string
	Kind       ProductKind
	ID         int
}

// Key returns a unique deduplication key for the item.
func (i Item) Key() string {
	return fmt.Sprintf("%s:%d", i.Kind, i.ID)
}

// ProductTypeOption maps the batch item kind to the ui.ProductTypeSelectOption
// expected by CourseDownloader.
func (i Item) ProductTypeOption() ui.ProductTypeSelectOption {
	switch i.Kind {
	case KindDaily:
		return ui.ProductTypeSelectOption{
			Index:              1,
			Text:               "每日一课",
			SourceType:         2,
			AcceptProductTypes: []string{"d"},
			NeedSelectArticle:  false,
			IsEnterpriseMode:   false,
		}
	case KindQCon:
		return ui.ProductTypeSelectOption{
			Index:              3,
			Text:               "大厂案例",
			SourceType:         4,
			AcceptProductTypes: []string{"q"},
			NeedSelectArticle:  false,
			IsEnterpriseMode:   false,
		}
	case KindUniversity:
		return ui.ProductTypeSelectOption{
			Index:              4,
			Text:               "训练营",
			SourceType:         5,
			AcceptProductTypes: []string{""},
			NeedSelectArticle:  true,
			IsEnterpriseMode:   false,
		}
	case KindEnterprise:
		return ui.ProductTypeSelectOption{
			Index:              0,
			Text:               "训练营",
			SourceType:         5,
			AcceptProductTypes: []string{"c44"},
			NeedSelectArticle:  true,
			IsEnterpriseMode:   true,
		}
	default:
		return ui.ProductTypeSelectOption{
			Index:              0,
			Text:               "普通课程",
			SourceType:         1,
			AcceptProductTypes: []string{"c1", "c3", "p35", "p29", "p30", "x", "c6"},
			NeedSelectArticle:  true,
			IsEnterpriseMode:   false,
		}
	}
}

// ParseFile reads and parses a plain-text course list file.
func ParseFile(path string, defaultEnterprise bool) ([]Item, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开批量课程文件失败: %w", err)
	}
	defer func() {
		_ = f.Close()
	}()
	return ParseReader(f, defaultEnterprise)
}

// ParseReader parses course entries from an io.Reader.
// Supported line formats:
//   - Blank lines and # comments are ignored (inline # comments also stripped)
//   - Plain numeric ID: "100056701"
//   - Explicit prefix: "column:100056701", "daily:100122405", "qcon:100110494", "university:419", "enterprise:100618109"
//   - Geektime URLs: column/intro, course/intro, opencourse/intro, opencourse/videointro,
//     dailylesson/detail, qconplus/detail, u.geekbang.org/lesson, b.geekbang.org/mall/product
func ParseReader(r io.Reader, defaultEnterprise bool) ([]Item, error) {
	scanner := bufio.NewScanner(r)
	var items []Item
	seen := make(map[string]bool)
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		raw := strings.TrimSpace(scanner.Text())
		// Strip UTF-8 BOM on first line if present
		if lineNum == 1 {
			raw = strings.TrimPrefix(raw, "\uFEFF")
		}
		line := stripInlineComment(raw)
		if line == "" {
			continue
		}

		item, err := parseLine(line, lineNum, defaultEnterprise)
		if err != nil {
			return nil, err
		}
		if seen[item.Key()] {
			continue
		}
		seen[item.Key()] = true
		items = append(items, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取批量课程文件失败: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("批量课程列表中没有有效条目")
	}
	return items, nil
}

func stripInlineComment(line string) string {
	// Keep URL fragments intact if line starts with http(s):// unless preceded by whitespace
	if strings.HasPrefix(line, "#") {
		return ""
	}
	if idx := strings.Index(line, " #"); idx >= 0 {
		line = line[:idx]
	} else if idx := strings.Index(line, "\t#"); idx >= 0 {
		line = line[:idx]
	} else if !strings.Contains(line, "://") {
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = line[:idx]
		}
	}
	return strings.TrimSpace(line)
}

func parseLine(line string, lineNum int, defaultEnterprise bool) (Item, error) {
	// 1. Plain numeric ID
	if id, err := strconv.Atoi(line); err == nil && id > 0 {
		kind := KindColumn
		if defaultEnterprise {
			kind = KindEnterprise
		}
		return Item{
			LineNumber: lineNum,
			Raw:        line,
			Kind:       kind,
			ID:         id,
		}, nil
	}

	// 2. URL format
	if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
		kind, id, err := parseURL(line)
		if err != nil {
			return Item{}, fmt.Errorf("第 %d 行无法解析 URL %q: %w", lineNum, line, err)
		}
		return Item{
			LineNumber: lineNum,
			Raw:        line,
			Kind:       kind,
			ID:         id,
		}, nil
	}

	// 3. Explicit prefix format: kind:id
	if parts := strings.SplitN(line, ":", 2); len(parts) == 2 {
		prefix := strings.ToLower(strings.TrimSpace(parts[0]))
		idStr := strings.TrimSpace(parts[1])
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			return Item{}, fmt.Errorf("第 %d 行课程 ID 无效: %q", lineNum, line)
		}
		kind, ok := parseKindPrefix(prefix)
		if !ok {
			return Item{}, fmt.Errorf("第 %d 行不支持的产品类型前缀 %q（支持: column, daily, qcon, university, enterprise）", lineNum, prefix)
		}
		return Item{
			LineNumber: lineNum,
			Raw:        line,
			Kind:       kind,
			ID:         id,
		}, nil
	}

	return Item{}, fmt.Errorf("第 %d 行格式无效: %q（支持课程 ID、极客时间 URL 或 type:id）", lineNum, line)
}

func parseKindPrefix(prefix string) (ProductKind, bool) {
	switch prefix {
	case "column", "course", "opencourse", "other":
		return KindColumn, true
	case "daily", "dailylesson":
		return KindDaily, true
	case "qcon", "qconplus":
		return KindQCon, true
	case "university", "camp", "u":
		return KindUniversity, true
	case "enterprise", "b":
		return KindEnterprise, true
	default:
		return "", false
	}
}

func parseURL(rawURL string) (ProductKind, int, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", 0, err
	}
	host := strings.ToLower(u.Hostname())
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 2 {
		return "", 0, fmt.Errorf("URL 路径缺少课程 ID")
	}

	lastID := func() (int, error) {
		id, err := strconv.Atoi(segs[len(segs)-1])
		if err != nil || id <= 0 {
			return 0, fmt.Errorf("无法从路径 %q 提取有效的数字 ID", u.Path)
		}
		return id, nil
	}

	switch host {
	case "u.geekbang.org":
		if segs[0] == "lesson" {
			id, err := strconv.Atoi(segs[1])
			if err != nil || id <= 0 {
				return "", 0, fmt.Errorf("无法从训练营链接提取有效的 class ID")
			}
			return KindUniversity, id, nil
		}
		return "", 0, fmt.Errorf("不支持的训练营链接路径 %q", u.Path)
	case "b.geekbang.org":
		if len(segs) >= 3 && segs[0] == "mall" && segs[1] == "product" {
			id, err := strconv.Atoi(segs[2])
			if err != nil || id <= 0 {
				return "", 0, fmt.Errorf("无法从企业版链接提取有效的课程 ID")
			}
			return KindEnterprise, id, nil
		}
		return "", 0, fmt.Errorf("不支持的企业版链接路径 %q", u.Path)
	case "time.geekbang.org":
		switch segs[0] {
		case "column", "course", "opencourse":
			id, err := lastID()
			return KindColumn, id, err
		case "dailylesson":
			id, err := lastID()
			return KindDaily, id, err
		case "qconplus":
			id, err := lastID()
			return KindQCon, id, err
		default:
			return "", 0, fmt.Errorf("不支持的极客时间链接路径 %q", u.Path)
		}
	default:
		return "", 0, fmt.Errorf("不支持的域名 %q", host)
	}
}
