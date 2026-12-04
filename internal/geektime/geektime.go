package geektime

import (
	"strconv"

	"github.com/go-resty/resty/v2"
	"github.com/nicoxiang/geektime-downloader/internal/geektime/response"
	"github.com/nicoxiang/geektime-downloader/internal/pkg/logger"
)

const (
	// DefaultBaseURL ...
	DefaultBaseURL = "https://time.geekbang.org"

	// V1ColumnArticlesPath get all articles summary info in one column
	V1ColumnArticlesPath = "/serv/v1/column/articles"
	// V1ChaptersPath get all chapter groups in one column
	V1ChaptersPath = "/serv/v1/chapters"
	// V1ArticlePath used in normal column
	V1ArticlePath = "/serv/v1/article"
	// V3ColumnInfoPath used in get normal column/video info
	V3ColumnInfoPath = "/serv/v3/column/info"
	// V3ProductInfoPath used in get daily lesson, qconplus product info
	V3ProductInfoPath = "/serv/v3/product/info"
	// V3ArticleInfoPath used in normal video, daily lesson, qconplus
	V3ArticleInfoPath = "/serv/v3/article/info"
	// V3VideoPlayAuthPath used in normal video, daily lesson, qconplus video play auth
	V3VideoPlayAuthPath = "/serv/v3/source_auth/video_play_auth"
	// V3NoteListPath used in get underlines and notes of one article
	V3NoteListPath = "/serv/v3/note/list"

	// GeekBangCookieDomain ...
	GeekBangCookieDomain = ".geekbang.org"

	// GCID ...
	GCID = "GCID"
	// GCESS ...
	GCESS = "GCESS"
)

// Chapter represents a chapter group in a column.
type Chapter struct {
	ID    string
	Title string
}

// Course ...
type Course struct {
	Access      bool
	ID          int
	Title       string
	Subtitle    string
	AuthorName  string
	AuthorIntro string
	CoverURL    string
	Type        string
	IsVideo     bool
	ShowChapter bool
	Chapters    []Chapter
	Articles    []Article
}

// Article ...
type Article struct {
	AID          int
	ChapterID    string
	SectionTitle string
	Title        string
}

// CourseInfo get narmal geektime course info
func (c *Client) CourseInfo(productID int) (Course, error) {
	var p Course
	var err error
	p, err = c.columnInfo(productID)
	if err != nil {
		return p, err
	}

	var articles []Article
	articles, err = c.columnArticles(productID)
	if err != nil {
		return p, err
	}
	p.Articles = articles

	if p.ShowChapter {
		chapters, chErr := c.columnChapters(productID)
		if chErr != nil {
			logger.Warnf("Failed to fetch column chapters for productID %d: %v", productID, chErr)
		} else {
			p.Chapters = chapters
		}
	}

	return p, nil
}

// V1ArticleInfo ...
func (c *Client) V1ArticleInfo(articleID int) (response.V1ArticleResponse, error) {
	var res response.V1ArticleResponse
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V1ArticlePath,
		nil,
		map[string]interface{}{
			"id":                strconv.Itoa(articleID),
			"include_neighbors": true,
			"is_freelyread":     true,
			"reverse":           false,
		},
		&res,
	)
	if _, err := c.do(r); err != nil {
		return response.V1ArticleResponse{}, err
	}
	return res, nil
}

// ProductInfo used to get daily lesson or qconplus product info
func (c *Client) ProductInfo(productID int) (response.V3ProductInfoResponse, error) {
	var res response.V3ProductInfoResponse
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V3ProductInfoPath,
		nil,
		map[string]interface{}{
			"id": productID,
		},
		&res,
	)
	if _, err := c.do(r); err != nil {
		return response.V3ProductInfoResponse{}, err
	}
	return res, nil
}

// V3ArticleInfo used to get daily lesson or qconplus article info
func (c *Client) V3ArticleInfo(articleID int) (response.V3ArticleInfoResponse, error) {
	var res response.V3ArticleInfoResponse
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V3ArticleInfoPath,
		nil,
		map[string]interface{}{
			"id": articleID,
		},
		&res,
	)
	if _, err := c.do(r); err != nil {
		return response.V3ArticleInfoResponse{}, err
	}
	return res, nil
}

// VideoPlayAuth get play auth string
func (c *Client) VideoPlayAuth(articleID, sourceType int, videoID string) (string, error) {
	var res response.V3VideoPlayAuthResponse
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V3VideoPlayAuthPath,
		nil,
		map[string]interface{}{
			"aid":         articleID,
			"source_type": sourceType,
			"video_id":    videoID,
		},
		&res,
	)
	if _, err := c.do(r); err != nil {
		return "", err
	}
	return res.Data.PlayAuth, nil
}

// NoteList get underlines and notes of one article
func (c *Client) NoteList(articleID int) (response.V3NoteListResponse, error) {
	var res response.V3NoteListResponse
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V3NoteListPath,
		nil,
		map[string]interface{}{
			"aid":  articleID,
			"type": 1,
			"size": 500,
		},
		&res,
	)
	if _, err := c.do(r); err != nil {
		return response.V3NoteListResponse{}, err
	}
	return res, nil
}

// columnInfo get normal column info, like v3 product info
func (c *Client) columnInfo(productID int) (Course, error) {
	var res response.V3ColumnInfoResponse
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V3ColumnInfoPath,
		nil,
		map[string]interface{}{
			"product_id":             productID,
			"with_recommend_article": true,
		},
		&res,
	)
	if _, err := c.do(r); err != nil {
		return Course{}, err
	}

	coverURL := res.Data.Cover.Rectangle
	if coverURL == "" {
		coverURL = res.Data.Cover.Square
	}

	return Course{
		Access:      res.Data.Extra.Sub.AccessMask > 0,
		ID:          res.Data.ID,
		Type:        res.Data.Type,
		Title:       res.Data.Title,
		Subtitle:    res.Data.Subtitle,
		AuthorName:  res.Data.Author.Name,
		AuthorIntro: res.Data.Author.Intro,
		CoverURL:    coverURL,
		IsVideo:     res.Data.IsVideo,
		ShowChapter: res.Data.ShowChapter,
	}, nil
}

// columnChapters calls geektime API to get chapter list of a column.
func (c *Client) columnChapters(cid int) ([]Chapter, error) {
	res := &response.V1ChaptersResponse{}
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V1ChaptersPath,
		nil,
		map[string]interface{}{
			"cid": strconv.Itoa(cid),
		},
		res,
	)
	if _, err := c.do(r); err != nil {
		return nil, err
	}

	chapters := make([]Chapter, 0, len(res.Data))
	for _, v := range res.Data {
		id := string(v.ID)
		if id == "" || v.Title == "" {
			continue
		}
		chapters = append(chapters, Chapter{
			ID:    id,
			Title: v.Title,
		})
	}
	return chapters, nil
}

// columnArticles call geektime api to get article list
func (c *Client) columnArticles(cid int) ([]Article, error) {
	res := &response.V1ColumnArticlesResponse{}
	r := c.newRequest(
		resty.MethodPost,
		c.apiBaseURL(),
		V1ColumnArticlesPath,
		nil,
		map[string]interface{}{
			"cid":    strconv.Itoa(cid),
			"order":  "earliest",
			"prev":   0,
			"sample": false,
			"size":   1000, //get all articles
		},
		res,
	)
	if _, err := c.do(r); err != nil {
		return nil, err
	}

	var articles []Article
	for _, v := range res.Data.List {
		articles = append(articles, Article{
			AID:       v.ID,
			ChapterID: string(v.ChapterID),
			Title:     v.ArticleTitle,
		})
	}
	return articles, nil
}

func IsTextCourse(course Course) bool {
	return !course.IsVideo
}
