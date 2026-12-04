package batch

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nicoxiang/geektime-downloader/internal/geektime"
)

func TestParseReader_SupportedFormatsAndDedup(t *testing.T) {
	input := "\uFEFF" + `
# 注释行
100056701 # 行内注释
https://time.geekbang.org/column/intro/100056701
https://time.geekbang.org/course/intro/100551201
https://time.geekbang.org/opencourse/videointro/100546701
https://time.geekbang.org/dailylesson/detail/100122405
https://time.geekbang.org/qconplus/detail/100110494
https://u.geekbang.org/lesson/419?article=535616
https://b.geekbang.org/mall/product/100618109

COLUMN:100020801
daily:100122406
qcon:100110495
university:420
enterprise:100618110
`

	items, err := ParseReader(strings.NewReader(input), false)
	if err != nil {
		t.Fatalf("ParseReader failed: %v", err)
	}

	want := []struct {
		kind ProductKind
		id   int
	}{
		{KindColumn, 100056701}, // deduplicated with URL line
		{KindColumn, 100551201},
		{KindColumn, 100546701},
		{KindDaily, 100122405},
		{KindQCon, 100110494},
		{KindUniversity, 419},
		{KindEnterprise, 100618109},
		{KindColumn, 100020801},
		{KindDaily, 100122406},
		{KindQCon, 100110495},
		{KindUniversity, 420},
		{KindEnterprise, 100618110},
	}

	if len(items) != len(want) {
		t.Fatalf("got %d items, want %d: %+v", len(items), len(want), items)
	}
	for i, w := range want {
		if items[i].Kind != w.kind || items[i].ID != w.id {
			t.Errorf("item[%d] = (%s, %d), want (%s, %d)", i, items[i].Kind, items[i].ID, w.kind, w.id)
		}
	}
}

func TestParseReader_DefaultEnterprise(t *testing.T) {
	items, err := ParseReader(strings.NewReader("100618109\n"), true)
	if err != nil {
		t.Fatalf("ParseReader failed: %v", err)
	}
	if len(items) != 1 || items[0].Kind != KindEnterprise || items[0].ID != 100618109 {
		t.Fatalf("unexpected item: %+v", items)
	}
}

func TestParseReader_Errors(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"empty", "\n# only comments\n   \n"},
		{"invalid_line", "not-a-course\n"},
		{"invalid_prefix", "unknown:12345\n"},
		{"invalid_url_host", "https://example.com/column/intro/123\n"},
		{"invalid_url_id", "https://time.geekbang.org/column/intro/abc\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseReader(strings.NewReader(tc.input), false); err == nil {
				t.Errorf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

type mockExecutor struct {
	fn    func(ctx context.Context, item Item) (string, error)
	calls []int
}

func (m *mockExecutor) Execute(ctx context.Context, item Item) (string, error) {
	m.calls = append(m.calls, item.ID)
	return m.fn(ctx, item)
}

func TestRunner_ContinueOnNonFatalError(t *testing.T) {
	items := []Item{
		{LineNumber: 1, Raw: "1001", Kind: KindColumn, ID: 1001},
		{LineNumber: 2, Raw: "1002", Kind: KindColumn, ID: 1002},
		{LineNumber: 3, Raw: "1003", Kind: KindColumn, ID: 1003},
	}

	exec := &mockExecutor{
		fn: func(_ context.Context, item Item) (string, error) {
			if item.ID == 1002 {
				return "未购课程", errors.New("尚未购买该课程")
			}
			return "正常课程", nil
		},
	}

	var buf bytes.Buffer
	runner := NewRunnerWithExecutor(exec, 0, &buf)
	summary, err := runner.Run(context.Background(), items)
	if err == nil {
		t.Fatalf("expected non-nil error when some courses fail")
	}

	if len(exec.calls) != 3 {
		t.Fatalf("expected all 3 courses to be attempted, got calls: %v", exec.calls)
	}
	if len(summary.Succeeded) != 2 || len(summary.Failed) != 1 || len(summary.Pending) != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if !strings.Contains(buf.String(), "总计: 3 | 成功: 2 | 失败: 1 | 未执行: 0") {
		t.Errorf("unexpected summary output:\n%s", buf.String())
	}
}

func TestRunner_AbortImmediatelyOnRateLimit(t *testing.T) {
	items := []Item{
		{LineNumber: 1, Raw: "1001", Kind: KindColumn, ID: 1001},
		{LineNumber: 2, Raw: "1002", Kind: KindColumn, ID: 1002},
		{LineNumber: 3, Raw: "1003", Kind: KindColumn, ID: 1003},
		{LineNumber: 4, Raw: "1004", Kind: KindColumn, ID: 1004},
	}

	exec := &mockExecutor{
		fn: func(_ context.Context, item Item) (string, error) {
			if item.ID == 1002 {
				return "触发限流的课", geektime.ErrGeekTimeRateLimit
			}
			return "正常课程", nil
		},
	}

	var buf bytes.Buffer
	runner := NewRunnerWithExecutor(exec, 0, &buf)
	summary, err := runner.Run(context.Background(), items)
	if !errors.Is(err, geektime.ErrGeekTimeRateLimit) {
		t.Fatalf("expected ErrGeekTimeRateLimit, got %v", err)
	}

	// Must stop immediately after 1002; 1003 and 1004 must NOT be executed
	if len(exec.calls) != 2 || exec.calls[0] != 1001 || exec.calls[1] != 1002 {
		t.Fatalf("expected calls [1001 1002], got %v", exec.calls)
	}
	if len(summary.Succeeded) != 1 || len(summary.Failed) != 1 || len(summary.Pending) != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Pending[0].ID != 1003 || summary.Pending[1].ID != 1004 {
		t.Fatalf("unexpected pending items: %+v", summary.Pending)
	}
	if !strings.Contains(buf.String(), "未执行列表") || !strings.Contains(buf.String(), "1003") || !strings.Contains(buf.String(), "1004") {
		t.Errorf("expected pending items in summary output:\n%s", buf.String())
	}
}

func TestRunner_AbortImmediatelyOnAuthFailed(t *testing.T) {
	items := []Item{
		{LineNumber: 1, Raw: "1001", Kind: KindColumn, ID: 1001},
		{LineNumber: 2, Raw: "1002", Kind: KindColumn, ID: 1002},
	}

	exec := &mockExecutor{
		fn: func(_ context.Context, item Item) (string, error) {
			return "", geektime.ErrAuthFailed
		},
	}

	var buf bytes.Buffer
	runner := NewRunnerWithExecutor(exec, 0, &buf)
	summary, err := runner.Run(context.Background(), items)
	if !errors.Is(err, geektime.ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed, got %v", err)
	}
	if len(exec.calls) != 1 || len(summary.Pending) != 1 {
		t.Fatalf("expected immediate abort after first item, calls=%v pending=%v", exec.calls, summary.Pending)
	}
}
