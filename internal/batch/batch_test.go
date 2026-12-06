package batch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nicoxiang/geektime-downloader/internal/course"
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
		{KindColumn, 100056701},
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
	fn    func(ctx context.Context, item Item, obs course.ProgressObserver) (ExecOutcome, error)
	calls []int
}

func (m *mockExecutor) Execute(ctx context.Context, item Item, obs course.ProgressObserver) (ExecOutcome, error) {
	m.calls = append(m.calls, item.ID)
	return m.fn(ctx, item, obs)
}

func TestRunner_ContinueOnNonFatalError(t *testing.T) {
	items := []Item{
		{LineNumber: 1, Raw: "1001", Kind: KindColumn, ID: 1001},
		{LineNumber: 2, Raw: "1002", Kind: KindColumn, ID: 1002},
		{LineNumber: 3, Raw: "1003", Kind: KindColumn, ID: 1003},
	}

	exec := &mockExecutor{
		fn: func(_ context.Context, item Item, _ course.ProgressObserver) (ExecOutcome, error) {
			if item.ID == 1002 {
				return ExecOutcome{Title: "未购课程"}, errors.New("尚未购买该课程")
			}
			return ExecOutcome{Title: "正常课程"}, nil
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
	if !strings.Contains(buf.String(), "总计: 3 | 成功: 2 | 跳过: 0 | 失败: 1 | 未执行: 0") {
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
		fn: func(_ context.Context, item Item, _ course.ProgressObserver) (ExecOutcome, error) {
			if item.ID == 1002 {
				return ExecOutcome{Title: "触发限流的课"}, geektime.ErrGeekTimeRateLimit
			}
			return ExecOutcome{Title: "正常课程"}, nil
		},
	}

	var buf bytes.Buffer
	runner := NewRunnerWithExecutor(exec, 0, &buf)
	summary, err := runner.Run(context.Background(), items)
	if !errors.Is(err, geektime.ErrGeekTimeRateLimit) {
		t.Fatalf("expected ErrGeekTimeRateLimit, got %v", err)
	}

	if len(exec.calls) != 2 || exec.calls[0] != 1001 || exec.calls[1] != 1002 {
		t.Fatalf("expected calls [1001 1002], got %v", exec.calls)
	}
	if len(summary.Succeeded) != 1 || len(summary.Failed) != 1 || len(summary.Pending) != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Pending[0].ID != 1003 || summary.Pending[1].ID != 1004 {
		t.Fatalf("unexpected pending items: %+v", summary.Pending)
	}
}

func TestRunner_SQLiteProgressResumeAndRetryFailed(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, DefaultProgressDBName)
	store, err := OpenProgressStore(dbPath)
	if err != nil {
		t.Fatalf("OpenProgressStore failed: %v", err)
	}
	defer func() {
		_ = store.Close()
	}()

	items := []Item{
		{LineNumber: 1, Raw: "1001", Kind: KindColumn, ID: 1001},
		{LineNumber: 2, Raw: "1002", Kind: KindColumn, ID: 1002},
		{LineNumber: 3, Raw: "1003", Kind: KindColumn, ID: 1003},
	}

	// First run: 1001 succeeds, 1002 has partial resource failure (pdf timeout), 1003 hits 451 rate limit
	exec1 := &mockExecutor{
		fn: func(_ context.Context, item Item, obs course.ProgressObserver) (ExecOutcome, error) {
			switch item.ID {
			case 1001:
				obs.OnResource(11, "01 导读", "pdf", StatusDone, "")
				obs.OnResource(11, "01 导读", "md", StatusDone, "")
				return ExecOutcome{Title: "课程一", IsVideo: false}, nil
			case 1002:
				obs.OnResource(21, "01 原理", "md", StatusDone, "")
				obs.OnResource(21, "01 原理", "pdf", StatusFailed, "chrome timeout")
				return ExecOutcome{Title: "课程二", IsVideo: false}, &course.PartialFailureError{FailedCount: 1}
			case 1003:
				return ExecOutcome{Title: "课程三", IsVideo: true}, geektime.ErrGeekTimeRateLimit
			default:
				return ExecOutcome{}, nil
			}
		},
	}

	var buf1 bytes.Buffer
	runner1 := NewRunnerWithExecutor(exec1, 0, &buf1, RunnerOptions{
		Store:          store,
		WantOutputMask: 15,
		WantQuality:    "hd",
	})
	sum1, err := runner1.Run(context.Background(), items)
	if !errors.Is(err, geektime.ErrGeekTimeRateLimit) {
		t.Fatalf("run 1 expected rate limit error, got %v", err)
	}
	if len(sum1.Succeeded) != 1 || len(sum1.Failed) != 2 {
		t.Fatalf("run 1 unexpected summary: %+v", sum1)
	}

	// Verify SQLite records & companion log
	rec2, err := store.GetCourse("column:1002")
	if err != nil || rec2 == nil || rec2.Status != StatusPartialFailed {
		t.Fatalf("expected column:1002 status=%s, got %+v (err=%v)", StatusPartialFailed, rec2, err)
	}
	failedRes, err := store.ListFailedResources("column:1002")
	if err != nil || len(failedRes) != 1 || failedRes[0].Resource != "pdf" || failedRes[0].Error != "chrome timeout" {
		t.Fatalf("unexpected failed resources for column:1002: %+v (err=%v)", failedRes, err)
	}
	logBytes, err := os.ReadFile(store.LogPath())
	if err != nil || !strings.Contains(string(logBytes), "RES_FAIL") || !strings.Contains(string(logBytes), "chrome timeout") {
		t.Fatalf("expected RES_FAIL in companion log, got:\n%s", string(logBytes))
	}

	// Second run (--retry-failed): 1001 must be skipped with 0 Execute calls; 1002 & 1003 succeed
	exec2 := &mockExecutor{
		fn: func(_ context.Context, item Item, obs course.ProgressObserver) (ExecOutcome, error) {
			if item.ID == 1002 {
				obs.OnResource(21, "01 原理", "pdf", StatusDone, "")
				return ExecOutcome{Title: "课程二", IsVideo: false}, nil
			}
			return ExecOutcome{Title: "课程三", IsVideo: true}, nil
		},
	}

	var buf2 bytes.Buffer
	runner2 := NewRunnerWithExecutor(exec2, 0, &buf2, RunnerOptions{
		Store:           store,
		WantOutputMask:  15,
		WantQuality:     "hd",
		RetryFailedOnly: true,
	})
	sum2, err := runner2.Run(context.Background(), items)
	if err != nil {
		t.Fatalf("run 2 expected nil error, got %v", err)
	}
	if len(exec2.calls) != 2 || exec2.calls[0] != 1002 || exec2.calls[1] != 1003 {
		t.Fatalf("run 2 expected calls [1002 1003] (skipping done 1001), got %v", exec2.calls)
	}
	if len(sum2.Skipped) != 1 || len(sum2.Succeeded) != 2 || len(sum2.Failed) != 0 {
		t.Fatalf("run 2 unexpected summary: %+v", sum2)
	}

	// Third run (normal resume): all 3 courses are done -> all 3 skipped with 0 Execute calls
	exec3 := &mockExecutor{
		fn: func(_ context.Context, _ Item, _ course.ProgressObserver) (ExecOutcome, error) {
			t.Fatalf("Execute should not be called when all courses are already done")
			return ExecOutcome{}, nil
		},
	}
	var buf3 bytes.Buffer
	runner3 := NewRunnerWithExecutor(exec3, 0, &buf3, RunnerOptions{
		Store:          store,
		WantOutputMask: 15,
		WantQuality:    "hd",
	})
	sum3, err := runner3.Run(context.Background(), items)
	if err != nil {
		t.Fatalf("run 3 expected nil error, got %v", err)
	}
	if len(sum3.Skipped) != 3 || len(exec3.calls) != 0 {
		t.Fatalf("run 3 expected all 3 skipped with 0 calls, got skipped=%d calls=%v", len(sum3.Skipped), exec3.calls)
	}
}
