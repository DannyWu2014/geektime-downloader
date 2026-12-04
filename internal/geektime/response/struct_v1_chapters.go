package response

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// FlexID unmarshals JSON string or integer IDs into a string.
type FlexID string

// UnmarshalJSON accepts both quoted strings and JSON numbers.
func (f *FlexID) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = FlexID(s)
		return nil
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return err
	}
	*f = FlexID(strconv.FormatInt(n, 10))
	return nil
}

// V1ChaptersResponse represents the response of /serv/v1/chapters.
type V1ChaptersResponse struct {
	Code int `json:"code"`
	Data []struct {
		ID           FlexID `json:"id"`
		Title        string `json:"title"`
		ArticleCount int    `json:"article_count"`
	} `json:"data"`
}
