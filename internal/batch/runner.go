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

// ExecOutcome describes resolved metadata returned by executing a batch item.
type ExecOutcome struct {
	Title   string
	IsVideo bool
}

// Executor executes a single batch item download.
type Executor interface {
	Execute(ctx context.Context, item Item, observer course.ProgressObserver) (ExecOutcome, error)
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
	Skipped     []ItemResult
	Failed      []ItemResult
	Pending     []Item
	AbortReason error
}

// RunnerOptions configures optional progress persistence and resume behavior.
type RunnerOptions struct {
	Store           *ProgressStore
	WantOutputMask  int
	WantQuality     string
	RetryFailedOnly bool
}

// Runner executes a list of batch items serially with circuit-breaking on
// rate limit (451), auth failure (452), or context cancellation.
type Runner struct {
	executor       Executor
	courseInterval time.Duration
	out            io.Writer
	opts           RunnerOptions
}

// NewRunner creates a batch Runner backed by the real Geektime client and CourseDownloader.
func NewRunner(ctx context.Context, cfg *config.AppConfig, client *geektime.Client, store *ProgressStore) *Runner {
	sp := spinner.New(spinner.CharSets[4], 100*time.Millisecond)
	dl := course.NewCourseDownloader(ctx, cfg, client, sp)
	dl.SetContinueOnResourceError(true)
	return &Runner{
		executor:       &defaultExecutor{client: client, downloader: dl},
		courseInterval: time.Duration(cfg.CourseInterval) * time.Second,
		out:            os.Stdout,
		opts: RunnerOptions{
			Store:           store,
			WantOutputMask:  cfg.ColumnOutputType,
			WantQuality:     cfg.Quality,
			RetryFailedOnly: cfg.RetryFailed,
		},
	}
}

// NewRunnerWithExecutor creates a Runner with a custom Executor and output writer (primarily for tests).
func NewRunnerWithExecutor(exec Executor, courseInterval time.Duration, out io.Writer, opts ...RunnerOptions) *Runner {
	if out == nil {
		out = io.Discard
	}
	var opt RunnerOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	return &Runner{
		executor:       exec,
		courseInterval: courseInterval,
		out:            out,
		opts:           opt,
	}
}

type courseProgressObserver struct {
	store     *ProgressStore
	courseKey string
}

func (o *courseProgressObserver) OnResource(articleID int, articleTitle, resource, status, errMsg string) {
	if o == nil || o.store == nil {
		return
	}
	if err := o.store.RecordResource(o.courseKey, articleID, articleTitle, resource, status, errMsg); err != nil {
		logger.Warnf("Failed to record resource progress: %v", err)
	}
}

// Run processes items serially and prints a summary report when finished or aborted.
func (r *Runner) Run(ctx context.Context, items []Item) (Summary, error) {
	summary := Summary{
		Total: len(items),
	}

	fmt.Fprintf(r.out, "开始批量下载，共 %d 门课程\n", len(items))
	if r.opts.Store != nil {
		fmt.Fprintf(r.out, "进度数据库: %s\n进度日志:   %s\n", r.opts.Store.DBPath(), r.opts.Store.LogPath())
	}

	for i, item := range items {
		select {
		case <-ctx.Done():
			summary.AbortReason = ctx.Err()
			summary.Pending = append(summary.Pending, items[i:]...)
			if r.opts.Store != nil {
				_ = r.opts.Store.RecordEvent("ABORT", item.Key(), 0, "", "", ctx.Err().Error())
			}
			r.printSummary(summary)
			return summary, ctx.Err()
		default:
		}

		// Resume / retry-failed check (0 API calls when already done)
		if r.opts.Store != nil {
			if r.opts.RetryFailedOnly {
				shouldRun, err := r.opts.Store.ShouldRunInRetryFailedMode(item.Key())
				if err != nil {
					logger.Warnf("Failed to query retry status for %s: %v", item.Key(), err)
				} else if !shouldRun {
					rec, _ := r.opts.Store.GetCourse(item.Key())
					title := ""
					if rec != nil {
						title = rec.Title
					}
					summary.Skipped = append(summary.Skipped, ItemResult{Item: item, Title: title})
					fmt.Fprintf(r.out, "[%d/%d] 已完成，跳过(--retry-failed): %s\n", i+1, len(items), displayTitle(item, title))
					continue
				}
			} else {
				skip, rec, err := r.opts.Store.ShouldSkipCourse(item.Key(), r.opts.WantOutputMask, r.opts.WantQuality)
				if err != nil {
					logger.Warnf("Failed to query course progress for %s: %v", item.Key(), err)
				} else if skip {
					title := ""
					if rec != nil {
						title = rec.Title
					}
					summary.Skipped = append(summary.Skipped, ItemResult{Item: item, Title: title})
					fmt.Fprintf(r.out, "[%d/%d] 已完成，跳过: %s\n", i+1, len(items), displayTitle(item, title))
					continue
				}
			}
		}

		fmt.Fprintf(r.out, "\n[%d/%d] 正在处理 %s (ID: %d, 类型: %s)...\n", i+1, len(items), item.Raw, item.ID, item.Kind)
		logger.Infof("Batch item start [%d/%d]: raw=%s, kind=%s, id=%d", i+1, len(items), item.Raw, item.Kind, item.ID)

		var obs course.ProgressObserver
		if r.opts.Store != nil {
			_ = r.opts.Store.UpsertCourse(CourseRecord{
				CourseKey: item.Key(),
				Raw:       item.Raw,
				Kind:      string(item.Kind),
				CourseID:  item.ID,
				Status:    StatusInProgress,
			})
			_ = r.opts.Store.RecordEvent("COURSE_START", item.Key(), 0, "", item.Raw, "")
			obs = &courseProgressObserver{store: r.opts.Store, courseKey: item.Key()}
		}

		outcome, err := r.executor.Execute(ctx, item, obs)
		if err != nil {
			if isFatalBatchError(err) {
				summary.AbortReason = err
				summary.Failed = append(summary.Failed, ItemResult{Item: item, Title: outcome.Title, Err: err})
				if i+1 < len(items) {
					summary.Pending = append(summary.Pending, items[i+1:]...)
				}
				if r.opts.Store != nil {
					_ = r.opts.Store.UpsertCourse(CourseRecord{
						CourseKey: item.Key(),
						Raw:       item.Raw,
						Kind:      string(item.Kind),
						CourseID:  item.ID,
						Title:     outcome.Title,
						IsVideo:   outcome.IsVideo,
						Status:    StatusInProgress,
						Error:     err.Error(),
					})
					_ = r.opts.Store.RecordEvent("ABORT", item.Key(), 0, "", outcome.Title, err.Error())
				}
				fmt.Fprintf(r.out, "\n[中止] 触发致命错误，立即停止后续下载: %v\n", err)
				logger.Errorf(err, "Batch aborted at item [%d/%d]: %s", i+1, len(items), item.Raw)
				r.printSummary(summary)
				return summary, err
			}

			courseStatus := StatusFailed
			eventType := "COURSE_FAIL"
			var partialErr *course.PartialFailureError
			if errors.As(err, &partialErr) {
				courseStatus = StatusPartialFailed
				eventType = "COURSE_PARTIAL"
			}

			summary.Failed = append(summary.Failed, ItemResult{Item: item, Title: outcome.Title, Err: err})
			if r.opts.Store != nil {
				_ = r.opts.Store.UpsertCourse(CourseRecord{
					CourseKey: item.Key(),
					Raw:       item.Raw,
					Kind:      string(item.Kind),
					CourseID:  item.ID,
					Title:     outcome.Title,
					IsVideo:   outcome.IsVideo,
					Status:    courseStatus,
					Error:     err.Error(),
				})
				_ = r.opts.Store.RecordEvent(eventType, item.Key(), 0, "", outcome.Title, err.Error())
			}
			fmt.Fprintf(r.out, "\n[%d/%d] 下载存在问题，已记录并跳过: %s (%v)\n", i+1, len(items), displayTitle(item, outcome.Title), err)
			logger.Errorf(err, "Batch item failed [%d/%d]: %s", i+1, len(items), item.Raw)
		} else {
			summary.Succeeded = append(summary.Succeeded, ItemResult{Item: item, Title: outcome.Title})
			if r.opts.Store != nil {
				epubStatus := ""
				if !outcome.IsVideo && (r.opts.WantOutputMask&8 != 0) {
					epubStatus = StatusDone
				}
				_ = r.opts.Store.UpsertCourse(CourseRecord{
					CourseKey:  item.Key(),
					Raw:        item.Raw,
					Kind:       string(item.Kind),
					CourseID:   item.ID,
					Title:      outcome.Title,
					IsVideo:    outcome.IsVideo,
					Status:     StatusDone,
					OutputMask: r.opts.WantOutputMask,
					Quality:    r.opts.WantQuality,
					EPUBStatus: epubStatus,
					Error:      "",
				})
				_ = r.opts.Store.RecordEvent("COURSE_DONE", item.Key(), 0, "", outcome.Title, "")
			}
			fmt.Fprintf(r.out, "\n[%d/%d] 完成: %s\n", i+1, len(items), displayTitle(item, outcome.Title))
			logger.Infof("Batch item succeeded [%d/%d]: %s", i+1, len(items), displayTitle(item, outcome.Title))
		}

		if i < len(items)-1 && r.courseInterval > 0 {
			if err := sleepWithContext(ctx, r.courseInterval); err != nil {
				summary.AbortReason = err
				summary.Pending = append(summary.Pending, items[i+1:]...)
				if r.opts.Store != nil {
					_ = r.opts.Store.RecordEvent("ABORT", item.Key(), 0, "", "", err.Error())
				}
				r.printSummary(summary)
				return summary, err
			}
		}
	}

	r.printSummary(summary)
	if len(summary.Failed) > 0 {
		return summary, fmt.Errorf("批量下载完成，但有 %d 门课程存在失败项", len(summary.Failed))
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
	fmt.Fprintf(r.out, "总计: %d | 成功: %d | 跳过: %d | 失败: %d | 未执行: %d\n",
		s.Total, len(s.Succeeded), len(s.Skipped), len(s.Failed), len(s.Pending))

	if s.AbortReason != nil {
		fmt.Fprintf(r.out, "中止原因: %v\n", s.AbortReason)
	}

	if len(s.Failed) > 0 {
		fmt.Fprintf(r.out, "\n失败列表:\n")
		for _, f := range s.Failed {
			fmt.Fprintf(r.out, "  - [行 %d] %s: %v\n", f.Item.LineNumber, displayTitle(f.Item, f.Title), f.Err)
			if r.opts.Store != nil {
				if failedRes, err := r.opts.Store.ListFailedResources(f.Item.Key()); err == nil && len(failedRes) > 0 {
					for _, res := range failedRes {
						fmt.Fprintf(r.out, "      * [%s] aid=%d %q -> %s\n", res.Resource, res.ArticleID, res.ArticleTitle, res.Error)
					}
				}
			}
		}
	}

	if len(s.Pending) > 0 {
		fmt.Fprintf(r.out, "\n未执行列表（重新运行原命令或加 --retry-failed 即可自动续跑）:\n")
		for _, p := range s.Pending {
			fmt.Fprintf(r.out, "  %s\n", p.Raw)
		}
	}
	if r.opts.Store != nil {
		fmt.Fprintf(r.out, "\n进度数据库: %s\n进度日志:   %s\n", r.opts.Store.DBPath(), r.opts.Store.LogPath())
	}
	fmt.Fprintf(r.out, "==============================================\n")
}

type defaultExecutor struct {
	client     *geektime.Client
	downloader *course.CourseDownloader
}

func (e *defaultExecutor) Execute(_ context.Context, item Item, observer course.ProgressObserver) (ExecOutcome, error) {
	e.downloader.SetProgressObserver(observer)
	defer e.downloader.SetProgressObserver(nil)

	productType := item.ProductTypeOption()

	switch item.Kind {
	case KindDaily, KindQCon:
		productInfo, err := e.client.ProductInfo(item.ID)
		if err != nil {
			return ExecOutcome{IsVideo: true}, err
		}
		title := productInfo.Data.Info.Title
		outcome := ExecOutcome{Title: title, IsVideo: true}
		if productInfo.Data.Info.Extra.Sub.AccessMask == 0 {
			return outcome, fmt.Errorf("尚未购买该课程")
		}
		err = e.downloader.DownloadSingleVideoProduct(
			title,
			productInfo.Data.Info.Article.ID,
			productType.SourceType,
		)
		return outcome, err

	case KindUniversity:
		c, err := e.client.UniversityClassInfo(item.ID)
		if err != nil {
			return ExecOutcome{IsVideo: true}, err
		}
		outcome := ExecOutcome{Title: c.Title, IsVideo: c.IsVideo}
		if !c.Access {
			return outcome, fmt.Errorf("尚未购买该课程")
		}
		return outcome, e.downloader.DownloadAll(c, productType)

	case KindEnterprise:
		c, err := e.client.EnterpriseCourseInfo(item.ID)
		if err != nil {
			return ExecOutcome{IsVideo: true}, err
		}
		outcome := ExecOutcome{Title: c.Title, IsVideo: c.IsVideo}
		if !c.Access {
			return outcome, fmt.Errorf("尚未购买该课程")
		}
		return outcome, e.downloader.DownloadAll(c, productType)

	default:
		c, err := e.client.CourseInfo(item.ID)
		if err != nil {
			return ExecOutcome{}, err
		}
		outcome := ExecOutcome{Title: c.Title, IsVideo: c.IsVideo}
		if !c.Access {
			return outcome, fmt.Errorf("尚未购买该课程")
		}
		return outcome, e.downloader.DownloadAll(c, productType)
	}
}
