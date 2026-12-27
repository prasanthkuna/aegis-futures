package polar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"encore.app/config"
)

// XClient polls original posts from the official X API.
type XClient struct {
	Bearer string
	HTTP   *http.Client
	UserID string
}

type xTimeline struct {
	Data []xPost `json:"data"`
}

type xPost struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
	AuthorID  string `json:"author_id"`
	NoteTweet *struct {
		Text string `json:"text"`
	} `json:"note_tweet"`
}

// FetchOriginals returns recent original posts with full text when available.
func (c *XClient) FetchOriginals(ctx context.Context) ([]Post, error) {
	if c == nil || strings.TrimSpace(c.Bearer) == "" {
		return nil, fmt.Errorf("x bearer token missing")
	}
	userID := c.UserID
	if userID == "" {
		userID = config.PolarUserID
	}
	q := url.Values{}
	q.Set("max_results", "20")
	q.Set("exclude", "replies,retweets")
	q.Set("tweet.fields", "created_at,text,note_tweet,author_id")
	endpoint := "https://api.x.com/2/users/" + userID + "/tweets?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.Bearer))
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 12 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("x api %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed xTimeline
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	out := make([]Post, 0, len(parsed.Data))
	for _, tw := range parsed.Data {
		created, err := time.Parse(time.RFC3339, tw.CreatedAt)
		if err != nil {
			created, err = time.Parse("2006-01-02T15:04:05.000Z", tw.CreatedAt)
			if err != nil {
				continue
			}
		}
		note := ""
		if tw.NoteTweet != nil {
			note = tw.NoteTweet.Text
		}
		out = append(out, Post{
			ID: tw.ID, Author: config.PolarAuthor, CreatedAt: created.UTC(),
			Text: FullText(tw.Text, note),
		})
	}
	return out, nil
}
