package batch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/briandowns/spinner"

	"github.com/nicoxiang/geektime-downloader/internal/config"
	"github.com/nicoxiang/geektime-downloader/internal/course"
	"github.com/nicoxiang/geektime-downloader/internal/geektime"
	"github.com/nicoxiang/geektime-downloader/internal/pkg/logger"
)

// Executor executes a single batch item download and returns the resolved course title.
type Executor interface {
	Execute(ctx context.Context, item Item) (title string, err error)
}

// ItemResult records the outcome of a single course in a batch run.
type ItemResult struct {
	Item  Item
	Title string
	Err   error
}

// Summary aggregates the outcome of a batch download run.
type Summary struct {
	Total       int
	Succeeded   []ItemResult
	Failed      []ItemResult
	Pending     []Item
	AbortReason error
}

// Runner executes a list of batch items serially with circuit-breaking on
// rate limit (451), auth failure (452), or context cancellation.
type Runner struct {
	executor       Executor
	courseInterval time.Duration
	out            io.Writer
}

// NewRunner creates a batch Runner backed by the real Geektime client and CourseDownloader.
func NewRunner(ctx context.Context, cfg *config.AppConfig, client *geektime.Client) *Runner {
	sp := spinner.New(spinner.CharSets[4], 100*time.Millisecond)
	dl := course.NewCourseDownloader(ctx, cfg, client, sp)
	return &Runner{
		executor:       &defaultExecutor{client: client, downloader: dl},
		courseInterval: time.Duration(cfg.CourseInterval) * time.Second,
		out:            os.Stdout,
	}
}

// NewRunnerWithExecutor creates a Runner with a custom Executor and output writer (primarily for tests).
func NewRunnerWithExecutor(exec Executor, courseInterval time.Duration, out io.Writer) *Runner {
	if out == nil {
		out = io.Discard
	}
	return &Runner{
		executor:       exec,
		courseInterval: courseInterval,
		out:            out,
	}
}

// Run processes items serially and prints a summary report when finished or aborted.
func (r *Runner) Run(ctx context.Context, items []Item) (Summary, error) {
	summary := Summary{
		Total: len(items),
	}

	fmt.Fprintf(r.out, "开始批量下载，共 %d 门课程\n", len(items))

	for i, item := range items {
		select {
		case <-ctx.Done():
			summary.AbortReason = ctx.Err()
			summary.Pending = append(summary.Pending, items[i:]...)
			r.printSummary(summary)
			return summary, ctx.Err()
		default:
		}

		fmt.Fprintf(r.out, "\n[%d/%d] 正在处理 %s (ID: %d, 类型: %s)...\n", i+1, len(items), item.Raw, item.ID, item.Kind)
		logger.Infof("Batch item start [%d/%d]: raw=%s, kind=%s, id=%d", i+1, len(items), item.Raw, item.Kind, item.ID)

		title, err := r.executor.Execute(ctx, item)
		if err != nil {
			if isFatalBatchError(err) {
				summary.AbortReason = err
				summary.Failed = append(summary.Failed, ItemResult{Item: item, Title: title, Err: err})
				if i+1 < len(items) {
					summary.Pending = append(summary.Pending, items[i+1:]...)
				}
				fmt.Fprintf(r.out, "\n[中止] 触发致命错误，立即停止后续下载: %v\n", err)
				logger.Errorf(err, "Batch aborted at item [%d/%d]: %s", i+1, len(items), item.Raw)
				r.printSummary(summary)
				return summary, err
			}

			summary.Failed = append(summary.Failed, ItemResult{Item: item, Title: title, Err: err})
			fmt.Fprintf(r.out, "[%d/%d] 下载失败，已跳过: %s (%v)\n", i+1, len(items), displayTitle(item, title), err)
			logger.Errorf(err, "Batch item failed [%d/%d]: %s", i+1, len(items), item.Raw)
		} else {
			summary.Succeeded = append(summary.Succeeded, ItemResult{Item: item, Title: title})
			fmt.Fprintf(r.out, "\n[%d/%d] 完成: %s\n", i+1, len(items), displayTitle(item, title))
			logger.Infof("Batch item succeeded [%d/%d]: %s", i+1, len(items), displayTitle(item, title))
		}

		if i < len(items)-1 && r.courseInterval > 0 {
			if err := sleepWithContext(ctx, r.courseInterval); err != nil {
				summary.AbortReason = err
				summary.Pending = append(summary.Pending, items[i+1:]...)
				r.printSummary(summary)
				return summary, err
			}
		}
	}

	r.printSummary(summary)
	if len(summary.Failed) > 0 {
		return summary, fmt.Errorf("批量下载完成，但有 %d 门课程失败", len(summary.Failed))
	}
	return summary, nil
}

func isFatalBatchError(err error) bool {
	return errors.Is(err, context.Canceled) ||
		errors.Is(err, geektime.ErrGeekTimeRateLimit) ||
		errors.Is(err, geektime.ErrAuthFailed)
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func displayTitle(item Item, title string) string {
	if title != "" {
		return fmt.Sprintf("《%s》(%d)", title, item.ID)
	}
	return item.Raw
}

func (r *Runner) printSummary(s Summary) {
	fmt.Fprintf(r.out, "\n================ 批量下载汇总 ================\n")
	fmt.Fprintf(r.out, "总计: %d | 成功: %d | 失败: %d | 未执行: %d\n",
		s.Total, len(s.Succeeded), len(s.Failed), len(s.Pending))

	if s.AbortReason != nil {
		fmt.Fprintf(r.out, "中止原因: %v\n", s.AbortReason)
	}

	if len(s.Failed) > 0 {
		fmt.Fprintf(r.out, "\n失败列表:\n")
		for _, f := range s.Failed {
			fmt.Fprintf(r.out, "  - [行 %d] %s: %v\n", f.Item.LineNumber, displayTitle(f.Item, f.Title), f.Err)
		}
	}

	if len(s.Pending) > 0 {
		fmt.Fprintf(r.out, "\n未执行列表（可直接复制到课程列表文件续跑）:\n")
		for _, p := range s.Pending {
			fmt.Fprintf(r.out, "  %s\n", p.Raw)
		}
	}
	fmt.Fprintf(r.out, "==============================================\n")
}

type defaultExecutor struct {
	client     *geektime.Client
	downloader *course.CourseDownloader
}

func (e *defaultExecutor) Execute(_ context.Context, item Item) (string, error) {
	productType := item.ProductTypeOption()

	switch item.Kind {
	case KindDaily, KindQCon:
		productInfo, err := e.client.ProductInfo(item.ID)
		if err != nil {
			return "", err
		}
		title := productInfo.Data.Info.Title
		if productInfo.Data.Info.Extra.Sub.AccessMask == 0 {
			return title, fmt.Errorf("尚未购买该课程")
		}
		err = e.downloader.DownloadSingleVideoProduct(
			title,
			productInfo.Data.Info.Article.ID,
			productType.SourceType,
		)
		return title, err

	case KindUniversity:
		c, err := e.client.UniversityClassInfo(item.ID)
		if err != nil {
			return "", err
		}
		if !c.Access {
			return c.Title, fmt.Errorf("尚未购买该课程")
		}
		return c.Title, e.downloader.DownloadAll(c, productType)

	case KindEnterprise:
		c, err := e.client.EnterpriseCourseInfo(item.ID)
		if err != nil {
			return "", err
		}
		if !c.Access {
			return c.Title, fmt.Errorf("尚未购买该课程")
		}
		return c.Title, e.downloader.DownloadAll(c, productType)

	default:
		c, err := e.client.CourseInfo(item.ID)
		if err != nil {
			return "", err
		}
		if !c.Access {
			return c.Title, fmt.Errorf("尚未购买该课程")
		}
		return c.Title, e.downloader.DownloadAll(c, productType)
	}
}
