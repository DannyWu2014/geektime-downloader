package course

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/briandowns/spinner"
	"golang.org/x/net/html"

	"github.com/nicoxiang/geektime-downloader/internal/audio"
	"github.com/nicoxiang/geektime-downloader/internal/config"
	"github.com/nicoxiang/geektime-downloader/internal/epub"
	"github.com/nicoxiang/geektime-downloader/internal/geektime"
	"github.com/nicoxiang/geektime-downloader/internal/markdown"
	"github.com/nicoxiang/geektime-downloader/internal/note"
	"github.com/nicoxiang/geektime-downloader/internal/pdf"
	"github.com/nicoxiang/geektime-downloader/internal/pkg/filenamify"
	"github.com/nicoxiang/geektime-downloader/internal/pkg/files"
	"github.com/nicoxiang/geektime-downloader/internal/pkg/logger"
	"github.com/nicoxiang/geektime-downloader/internal/ui"
	"github.com/nicoxiang/geektime-downloader/internal/video"
)

const (
	outputPDF   = 1 << 0 // 1
	outputMD    = 1 << 1 // 2
	outputAudio = 1 << 2 // 4
	outputEPUB  = 1 << 3 // 8

	epubCacheFolderName = ".epub-cache"
)

// ProgressObserver receives per-resource download outcome notifications.
type ProgressObserver interface {
	OnResource(articleID int, articleTitle, resource, status, errMsg string)
}

// PartialFailureError indicates that a course finished processing all items
// but one or more non-fatal resource downloads failed.
type PartialFailureError struct {
	FailedCount int
}

func (e *PartialFailureError) Error() string {
	return fmt.Sprintf("存在 %d 项资源下载失败，可查看进度库/日志并重试", e.FailedCount)
}

type CourseDownloader struct {
	ctx                     context.Context
	cfg                     *config.AppConfig
	geektimeClient          *geektime.Client
	concurrency             int
	waitRand                *rand.Rand
	downloadingSpinner      *spinner.Spinner
	observer                ProgressObserver
	continueOnResourceError bool
}

// SetProgressObserver attaches an optional per-resource progress observer.
func (d *CourseDownloader) SetProgressObserver(obs ProgressObserver) {
	d.observer = obs
}

// SetContinueOnResourceError configures whether non-fatal single-resource failures
// should be recorded and skipped instead of aborting the whole course.
func (d *CourseDownloader) SetContinueOnResourceError(enabled bool) {
	d.continueOnResourceError = enabled
}

func (d *CourseDownloader) recordResource(articleID int, articleTitle, resource, status, errMsg string) {
	if d.observer != nil {
		d.observer.OnResource(articleID, articleTitle, resource, status, errMsg)
	}
}

func isFatalDownloadError(err error) bool {
	return errors.Is(err, context.Canceled) ||
		errors.Is(err, geektime.ErrGeekTimeRateLimit) ||
		errors.Is(err, geektime.ErrAuthFailed)
}

func NewCourseDownloader(ctx context.Context, cfg *config.AppConfig, geektimeClient *geektime.Client, sp *spinner.Spinner) *CourseDownloader {
	concurrency := int(math.Ceil(float64(runtime.NumCPU()) / 2.0))
	if concurrency <= 0 {
		concurrency = 1
	}
	return &CourseDownloader{
		ctx:                ctx,
		cfg:                cfg,
		geektimeClient:     geektimeClient,
		concurrency:        concurrency,
		waitRand:           rand.New(rand.NewSource(time.Now().UnixNano())),
		downloadingSpinner: sp,
	}
}

// DownloadAll manages the bulk download process for all articles in a selected product (course).
// Returns an error if any step in the download process fails.
func (d *CourseDownloader) DownloadAll(course geektime.Course, productType ui.ProductTypeSelectOption) error {
	columnDir, err := d.mkDownloadColumnDir(course.Title)
	if err != nil {
		return err
	}

	if geektime.IsTextCourse(course) {
		needEPUB := d.cfg.ColumnOutputType&outputEPUB != 0
		epubPath := filepath.Join(columnDir, filenamify.Filenamify(course.Title)+epub.EPUBExtension)
		if d.allTextCourseOutputsExist(course, columnDir, epubPath, needEPUB) {
			fmt.Printf("专栏 《%s》 所有目标格式已存在，跳过下载\n", course.Title)
			return nil
		}

		fmt.Printf("正在下载专栏 《%s》 中的所有文章\n", course.Title)
		total := len(course.Articles)
		var downloaded int
		var failedCount int
		var epubArticles []epub.ArticleInput
		epubCacheDir := filepath.Join(columnDir, epubCacheFolderName)
		if needEPUB {
			epubArticles = make([]epub.ArticleInput, 0, total)
		}

		for _, article := range course.Articles {
			skipOther := d.skipDownloadTextArticle(article, columnDir, false, false)

			// If all per-article outputs exist and EPUB HTML cache exists, skip API call completely.
			if skipOther && needEPUB {
				if cachedHTML, ok := readEPUBHTMLCache(epubCacheDir, article.AID); ok {
					epubArticles = append(epubArticles, epub.ArticleInput{
						ID:        article.AID,
						ChapterID: article.ChapterID,
						Title:     article.Title,
						HTML:      cachedHTML,
					})
					increaseDownloadedTextArticleCount(total, &downloaded)
					continue
				}
			}

			if !skipOther || needEPUB {
				logger.Infof("Begin download article, articleID: %d, articleTitle: %s", article.AID, article.Title)
				articleContent, resFails, err := d.downloadTextArticle(course, article, columnDir, false, false, skipOther)
				if err != nil {
					if isFatalDownloadError(err) || !d.continueOnResourceError {
						return err
					}
					d.recordResource(article.AID, article.Title, "article", "failed", err.Error())
					failedCount++
					increaseDownloadedTextArticleCount(total, &downloaded)
					d.waitRandomTime()
					continue
				}
				failedCount += resFails
				if needEPUB {
					_ = writeEPUBHTMLCache(epubCacheDir, article.AID, articleContent)
					epubArticles = append(epubArticles, epub.ArticleInput{
						ID:        article.AID,
						ChapterID: article.ChapterID,
						Title:     article.Title,
						HTML:      articleContent,
					})
				}
				d.waitRandomTime()
			}
			increaseDownloadedTextArticleCount(total, &downloaded)
		}

		if needEPUB {
			if len(epubArticles) == len(course.Articles) {
				fmt.Printf("\n正在打包专栏 《%s》 为 EPUB 电子书...\n", course.Title)
				if err := buildCourseEPUB(d.ctx, course, epubArticles, epubPath); err != nil {
					d.recordResource(0, course.Title, "epub", "failed", err.Error())
					if isFatalDownloadError(err) || !d.continueOnResourceError {
						return err
					}
					failedCount++
				} else {
					d.recordResource(0, course.Title, "epub", "done", "")
					_ = os.RemoveAll(epubCacheDir)
					fmt.Printf("专栏 《%s》 EPUB 导出完成: %s\n", course.Title, epubPath)
				}
			} else {
				errMsg := fmt.Sprintf("仅收集到 %d/%d 篇文章，暂缓打包 EPUB（已保留缓存以便续跑）", len(epubArticles), len(course.Articles))
				d.recordResource(0, course.Title, "epub", "failed", errMsg)
				failedCount++
			}
		}

		if failedCount > 0 {
			return &PartialFailureError{FailedCount: failedCount}
		}
	} else {
		var failedCount int
		for _, article := range course.Articles {
			skip := d.skipDownloadVideoArticle(article, columnDir, false)
			// 训练营特殊处理，训练营只能从文章详情中获取当前文章是否是视频，训练营目前只支持下载视频类文章，
			// 下载所有时如果是文本类，直接跳过
			if productType.IsUniversity() {
				universityArticleDetail, err := d.geektimeClient.UniversityClassArticleDetail(course.ID, article.AID)
				if err != nil {
					d.recordResource(article.AID, article.Title, "video", "failed", err.Error())
					if isFatalDownloadError(err) || !d.continueOnResourceError {
						return err
					}
					failedCount++
					continue
				}
				if universityArticleDetail.Data.VideoID == "" {
					skip = true
				}
			}
			if skip {
				d.recordResource(article.AID, article.Title, "video", "skipped", "")
				continue
			}
			if err := d.downloadVideoArticle(course, productType, article, columnDir); err != nil {
				d.recordResource(article.AID, article.Title, "video", "failed", err.Error())
				if isFatalDownloadError(err) || !d.continueOnResourceError {
					return err
				}
				failedCount++
			} else {
				d.recordResource(article.AID, article.Title, "video", "done", "")
			}
			d.waitRandomTime()
		}
		if failedCount > 0 {
			return &PartialFailureError{FailedCount: failedCount}
		}
	}

	return nil
}

// DownloadArticle processes the download of a single article from Geektime.
// It handles both text-based courses and video content differently.
func (d *CourseDownloader) DownloadArticle(course geektime.Course, productType ui.ProductTypeSelectOption, article geektime.Article, overwrite bool) error {
	columnDir, err := d.mkDownloadColumnDir(course.Title)
	if err != nil {
		return err
	}

	if geektime.IsTextCourse(course) {
		d.downloadingSpinner.Prefix = fmt.Sprintf("[ 正在下载 《%s》... ]", article.Title)
		d.downloadingSpinner.Start()
		defer d.downloadingSpinner.Stop()
		skip := d.skipDownloadTextArticle(article, columnDir, overwrite, true)
		if skip {
			return nil
		}
		_, _, err := d.downloadTextArticle(course, article, columnDir, overwrite, true, false)
		return err
	} else {
		skip := d.skipDownloadVideoArticle(article, columnDir, overwrite)
		if skip {
			return nil
		}
		return d.downloadVideoArticle(course, productType, article, columnDir)
	}
}

// DownloadSingleVideoProduct downloads a single video product.
// 每日一课，大厂案例等
func (d *CourseDownloader) DownloadSingleVideoProduct(title string, articleID int, sourceType int) error {
	columnDir, err := d.mkDownloadColumnDir(title)
	if err != nil {
		return err
	}
	err = video.DownloadArticleVideo(d.ctx, d.geektimeClient, articleID, sourceType, columnDir, d.cfg.Quality, d.concurrency)
	if err != nil {
		d.recordResource(articleID, title, "video", "failed", err.Error())
		return err
	}
	d.recordResource(articleID, title, "video", "done", "")
	return nil
}

// DownloadArticleNote downloads underlines and notes of a single text article as markdown.
func (d *CourseDownloader) DownloadArticleNote(course geektime.Course, article geektime.Article) error {
	columnDir, err := d.mkDownloadColumnDir(course.Title)
	if err != nil {
		return err
	}
	d.downloadingSpinner.Prefix = fmt.Sprintf("[ 正在下载 《%s》 的笔记... ]", article.Title)
	d.downloadingSpinner.Start()
	defer d.downloadingSpinner.Stop()
	return note.Download(d.ctx, d.geektimeClient, article, columnDir)
}

// DownloadAllNotes downloads notes of all articles in a text course, merged into a single markdown file, and downloads all illustrations.
func (d *CourseDownloader) DownloadAllNotes(course geektime.Course) error {
	columnDir, err := d.mkDownloadColumnDir(course.Title)
	if err != nil {
		return err
	}

	fmt.Printf("正在导出专栏 《%s》 的所有笔记与配图\n", course.Title)
	d.downloadingSpinner.Start()
	defer d.downloadingSpinner.Stop()

	onProgress := func(current, total int, articleTitle string) {
		d.downloadingSpinner.Prefix = fmt.Sprintf("[ 正在下载笔记与配图 %d/%d 《%s》... ]", current, total, articleTitle)
	}

	if err := note.DownloadAll(d.ctx, d.geektimeClient, course, columnDir, onProgress, d.waitRandomTime); err != nil {
		return err
	}

	fileName := filepath.Join(columnDir, filenamify.Filenamify(course.Title)+"-笔记"+note.MDExtension)
	imagesDir := filepath.Join(columnDir, note.ImagesFolderName)
	fmt.Printf("\r专栏 《%s》 笔记与配图下载完成:\n- 笔记文件: %s\n- 配图目录: %s\n", course.Title, fileName, imagesDir)
	return nil
}


func increaseDownloadedTextArticleCount(total int, downloaded *int) {
	current := *downloaded + 1
	*downloaded = current
	if current > total {
		current = total
	}
	fmt.Printf("\r已完成下载%d/%d", current, total)
}

func (d *CourseDownloader) allTextCourseOutputsExist(course geektime.Course, columnDir, epubPath string, needEPUB bool) bool {
	if needEPUB && !files.CheckFileExists(epubPath) {
		return false
	}
	for _, article := range course.Articles {
		if !d.skipDownloadTextArticle(article, columnDir, false, false) {
			return false
		}
	}
	return true
}

func (d *CourseDownloader) skipDownloadTextArticle(article geektime.Article, columnDir string, overwrite bool, checkSingleEPUB bool) bool {
	if overwrite {
		return false
	}

	needDownloadPDF := d.cfg.ColumnOutputType&outputPDF != 0
	needDownloadMD := d.cfg.ColumnOutputType&outputMD != 0
	needDownloadAudio := d.cfg.ColumnOutputType&outputAudio != 0
	needDownloadEPUB := checkSingleEPUB && (d.cfg.ColumnOutputType&outputEPUB != 0)

	if needDownloadPDF {
		pdfFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+pdf.PDFExtension)
		if !files.CheckFileExists(pdfFileName) {
			return false
		}
	}
	if needDownloadMD {
		markdownFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+markdown.MDExtension)
		if !files.CheckFileExists(markdownFileName) {
			return false
		}
	}
	if needDownloadAudio {
		audioFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+audio.MP3Extension)
		if !files.CheckFileExists(audioFileName) {
			return false
		}
	}
	if needDownloadEPUB {
		epubFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+epub.EPUBExtension)
		if !files.CheckFileExists(epubFileName) {
			return false
		}
	}

	return true
}

// downloadTextArticle downloads the content of a Geektime text article in various formats (PDF, Markdown, Audio, EPUB, and Video).
// It returns the raw article HTML content and the number of non-fatal resource failures (when continueOnResourceError is enabled).
func (d *CourseDownloader) downloadTextArticle(
	course geektime.Course,
	article geektime.Article,
	columnDir string,
	overwrite bool,
	singleArticleEPUB bool,
	skipNonEPUB bool,
) (string, int, error) {
	needDownloadPDF := !skipNonEPUB && (d.cfg.ColumnOutputType&outputPDF != 0)
	needDownloadMD := !skipNonEPUB && (d.cfg.ColumnOutputType&outputMD != 0)
	needDownloadAudio := !skipNonEPUB && (d.cfg.ColumnOutputType&outputAudio != 0)
	needSingleEPUB := singleArticleEPUB && (d.cfg.ColumnOutputType&outputEPUB != 0)

	articleInfo, err := d.geektimeClient.V1ArticleInfo(article.AID)
	if err != nil {
		return "", 0, err
	}

	var failedCount int
	handleResErr := func(resource string, err error) error {
		d.recordResource(article.AID, article.Title, resource, "failed", err.Error())
		if isFatalDownloadError(err) || !d.continueOnResourceError {
			return err
		}
		failedCount++
		return nil
	}

	if !skipNonEPUB && !d.cfg.SkipEmbedVideo {
		// video exist in article content
		hasVideo, videoURL := getVideoURLFromArticleContent(articleInfo.Data.ArticleContent)
		if hasVideo && videoURL != "" {
			if err := video.DownloadMP4(d.ctx, article.Title, columnDir, []string{videoURL}, overwrite); err != nil {
				if retErr := handleResErr("embed_video", err); retErr != nil {
					return "", failedCount, retErr
				}
			} else {
				d.recordResource(article.AID, article.Title, "embed_video", "done", "")
			}
		}

		// inline video
		if len(articleInfo.Data.InlineVideoSubtitles) > 0 {
			videoURLs := make([]string, len(articleInfo.Data.InlineVideoSubtitles))
			for i, v := range articleInfo.Data.InlineVideoSubtitles {
				videoURLs[i] = v.VideoURL
			}
			if err := video.DownloadMP4(d.ctx, article.Title, columnDir, videoURLs, overwrite); err != nil {
				if retErr := handleResErr("embed_video", err); retErr != nil {
					return "", failedCount, retErr
				}
			} else {
				d.recordResource(article.AID, article.Title, "embed_video", "done", "")
			}
		}
	}

	if needDownloadPDF {
		pdfFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+pdf.PDFExtension)
		if !overwrite && files.CheckFileExists(pdfFileName) {
			d.recordResource(article.AID, article.Title, "pdf", "skipped", "")
		} else if err := pdf.PrintArticlePageToPDF(d.ctx,
			article,
			columnDir,
			d.geektimeClient.Cookies,
			d.cfg,
		); err != nil {
			if retErr := handleResErr("pdf", err); retErr != nil {
				return "", failedCount, retErr
			}
		} else {
			d.recordResource(article.AID, article.Title, "pdf", "done", "")
		}
	}

	if needDownloadMD {
		mdFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+markdown.MDExtension)
		if !overwrite && files.CheckFileExists(mdFileName) {
			d.recordResource(article.AID, article.Title, "md", "skipped", "")
		} else if err := markdown.Download(d.ctx,
			articleInfo.Data.ArticleContent,
			article.Title,
			columnDir,
			article.AID,
		); err != nil {
			if retErr := handleResErr("md", err); retErr != nil {
				return "", failedCount, retErr
			}
		} else {
			d.recordResource(article.AID, article.Title, "md", "done", "")
		}
	}

	if needDownloadAudio {
		audioFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+audio.MP3Extension)
		if !overwrite && files.CheckFileExists(audioFileName) {
			d.recordResource(article.AID, article.Title, "audio", "skipped", "")
		} else if err := audio.DownloadAudio(d.ctx, articleInfo.Data.AudioDownloadURL, columnDir, article.Title); err != nil {
			if retErr := handleResErr("audio", err); retErr != nil {
				return "", failedCount, retErr
			}
		} else {
			d.recordResource(article.AID, article.Title, "audio", "done", "")
		}
	}

	if needSingleEPUB {
		epubFileName := filepath.Join(columnDir, filenamify.Filenamify(article.Title)+epub.EPUBExtension)
		meta := epub.BookMeta{
			Identifier: fmt.Sprintf("urn:geektime:article:%d", article.AID),
			Title:      article.Title,
			Subtitle:   course.Title,
			Author:     course.AuthorName,
			CoverURL:   course.CoverURL,
		}
		articles := []epub.ArticleInput{
			{
				ID:    article.AID,
				Title: article.Title,
				HTML:  articleInfo.Data.ArticleContent,
			},
		}
		if err := epub.NewBuilder().Build(d.ctx, meta, nil, articles, epubFileName); err != nil {
			if retErr := handleResErr("epub", err); retErr != nil {
				return "", failedCount, retErr
			}
		} else {
			d.recordResource(article.AID, article.Title, "epub", "done", "")
		}
	}

	return articleInfo.Data.ArticleContent, failedCount, nil
}

func readEPUBHTMLCache(cacheDir string, aid int) (string, bool) {
	b, err := os.ReadFile(filepath.Join(cacheDir, strconv.Itoa(aid)+".html"))
	if err != nil {
		return "", false
	}
	return string(b), true
}

func writeEPUBHTMLCache(cacheDir string, aid int, htmlContent string) error {
	if err := os.MkdirAll(cacheDir, os.ModePerm); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(cacheDir, strconv.Itoa(aid)+".html"), []byte(htmlContent), 0o644)
}

func buildCourseEPUB(ctx context.Context, course geektime.Course, articles []epub.ArticleInput, outputPath string) error {
	description := course.Subtitle
	if description == "" {
		description = course.AuthorIntro
	}
	meta := epub.BookMeta{
		Identifier:  fmt.Sprintf("urn:geektime:course:%d", course.ID),
		Title:       course.Title,
		Subtitle:    course.Subtitle,
		Author:      course.AuthorName,
		Description: description,
		CoverURL:    course.CoverURL,
	}
	chapters := make([]epub.Chapter, 0, len(course.Chapters))
	for _, ch := range course.Chapters {
		chapters = append(chapters, epub.Chapter{
			ID:    ch.ID,
			Title: ch.Title,
		})
	}
	return epub.NewBuilder().Build(ctx, meta, chapters, articles, outputPath)
}

func (d *CourseDownloader) skipDownloadVideoArticle(article geektime.Article, columnDir string, overwrite bool) bool {
	dir := columnDir
	fileName := filenamify.Filenamify(article.Title) + video.TSExtension
	fullPath := filepath.Join(dir, fileName)
	if files.CheckFileExists(fullPath) && !overwrite {
		return true
	}
	return false
}

// downloadVideoArticle downloads a video article to the specified column directory.
// It handles different types of video content including university courses, enterprise content,
// and regular article videos.
func (d *CourseDownloader) downloadVideoArticle(course geektime.Course, productType ui.ProductTypeSelectOption, article geektime.Article, columnDir string) error {
	dir := columnDir
	var err error
	if article.SectionTitle != "" {
		dir, err = d.mkDownloadProjectSectionDir(columnDir, article.SectionTitle)
		if err != nil {
			return err
		}
	}

	if productType.IsUniversity() {
		err = video.DownloadUniversityVideo(d.ctx, d.geektimeClient, article.AID, course, dir, d.cfg.Quality, d.concurrency)
	} else if d.cfg.IsEnterprise {
		err = video.DownloadEnterpriseArticleVideo(d.ctx, d.geektimeClient, article.AID, dir, d.cfg.Quality, d.concurrency)
	} else {
		err = video.DownloadArticleVideo(d.ctx, d.geektimeClient, article.AID, productType.SourceType, dir, d.cfg.Quality, d.concurrency)
	}
	return err
}

// mkDownloadColumnDir creates a directory for downloading a column with the given columnName.
func (d *CourseDownloader) mkDownloadColumnDir(columnName string) (string, error) {
	path := filepath.Join(d.cfg.DownloadFolder, filenamify.Filenamify(columnName))
	err := os.MkdirAll(path, os.ModePerm)
	if err != nil {
		return "", err
	}
	return path, nil
}

// mkDownloadProjectSectionDir creates a sub directory for project sections.
func (d *CourseDownloader) mkDownloadProjectSectionDir(projectDir, sectionName string) (string, error) {
	path := filepath.Join(projectDir, filenamify.Filenamify(sectionName))
	err := os.MkdirAll(path, os.ModePerm)
	if err != nil {
		return "", err
	}
	return path, nil
}

// Sometime video exist in article content, see issue #104
// <p>
// <video poster="https://static001.geekbang.org/resource/image/6a/f7/6ada085b44eddf37506b25ad188541f7.jpg" preload="none" controls="">
// <source src="https://media001.geekbang.org/customerTrans/fe4a99b62946f2c31c2095c167b26f9c/30d99c0d-16d14089303-0000-0000-01d-dbacd.mp4" type="video/mp4">
// <source src="https://media001.geekbang.org/2ce11b32e3e740ff9580185d8c972303/a01ad13390fe4afe8856df5fb5d284a2-f2f547049c69fa0d4502ab36d42ea2fa-sd.m3u8" type="application/x-mpegURL">
// <source src="https://media001.geekbang.org/2ce11b32e3e740ff9580185d8c972303/a01ad13390fe4afe8856df5fb5d284a2-2528b0077e78173fd8892de4d7b8c96d-hd.m3u8" type="application/x-mpegURL"></video>
// </p>
func getVideoURLFromArticleContent(content string) (hasVideo bool, videoURL string) {
	if !strings.Contains(content, "<video") || !strings.Contains(content, "<source") {
		return false, ""
	}
	doc, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return false, ""
	}
	hasVideo, videoURL = false, ""
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "video" {
			hasVideo = true
		}
		if n.Type == html.ElementNode && n.Data == "source" {
			for _, a := range n.Attr {
				if a.Key == "src" && hasVideo && strings.HasSuffix(a.Val, ".mp4") {
					videoURL = a.Val
					break
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f(c)
		}
	}
	f(doc)
	return hasVideo, videoURL
}

// waitRandomTime wait interval seconds of time plus a 2000ms max jitter
func (d *CourseDownloader) waitRandomTime() {
	randomMillis := d.cfg.Interval*1000 + d.waitRand.Intn(2000)
	timer := time.NewTimer(time.Duration(randomMillis) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-d.ctx.Done():
	case <-timer.C:
	}
}
