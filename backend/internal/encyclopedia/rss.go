package encyclopedia

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// TextSummarizer 将英文足球新闻摘要为 2–3 句客观中文（默认由 mimo-v2.6-flash 实现）。
type TextSummarizer interface {
	SummarizeNewsZH(ctx context.Context, title, desc string) (string, error)
}

type RSSFetcher struct {
	store      *Store
	summarizer TextSummarizer
	httpClient *http.Client
	maxPerFeed int
	maxGlobal  int
}

type RSSFetchReport struct {
	FetchedFeeds int            `json:"fetchedFeeds"`
	Inserted     int            `json:"inserted"`
	Skipped      int            `json:"skipped"`
	Pruned       int64          `json:"pruned"`
	FeedErrors   map[string]string `json:"feedErrors,omitempty"`
}

func NewRSSFetcher(store *Store, summarizer TextSummarizer) *RSSFetcher {
	return &RSSFetcher{
		store:      store,
		summarizer: summarizer,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
			},
		},
		maxPerFeed: 25,
		maxGlobal:  60,
	}
}

type rssDocument struct {
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// ParseRSSXML 解析标准 RSS 2.0 XML，仅保留 72 小时内的有效条目。
func ParseRSSXML(data []byte, now time.Time, maxItems int) ([]rssItem, error) {
	var doc rssDocument
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	cutoff := now.Add(-NewsFreshWindow)
	out := make([]rssItem, 0, len(doc.Channel.Items))
	for _, it := range doc.Channel.Items {
		title := cleanText(it.Title)
		link := strings.TrimSpace(it.Link)
		if title == "" || link == "" {
			continue
		}
		pub := parseRSSDate(it.PubDate)
		if !pub.IsZero() && pub.Before(cutoff) {
			continue
		}
		it.Title = title
		it.Link = link
		it.Description = cleanText(it.Description)
		out = append(out, it)
		if maxItems > 0 && len(out) >= maxItems {
			break
		}
	}
	return out, nil
}

func cleanText(s string) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

func parseRSSDate(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		time.RFC3339,
		"Mon, 2 Jan 2006 15:04:05 MST",
		"Mon, 2 Jan 2006 15:04:05 -0700",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(s))))
	return hex.EncodeToString(sum[:])
}

// FetchAll 拉取所有启用的 RSS 源，链接+标题双去重，中文摘要并嵌入后入库，最后清理超 30 天旧新闻。
func (f *RSSFetcher) FetchAll(ctx context.Context) (RSSFetchReport, error) {
	report := RSSFetchReport{FeedErrors: map[string]string{}}
	feeds, err := f.store.ListRSSFeeds(ctx)
	if err != nil {
		return report, err
	}
	entities, _ := f.store.ListEntities(ctx)
	now := time.Now().UTC()
	globalInserted := 0

	for _, feed := range feeds {
		if !feed.Enabled {
			continue
		}
		if globalInserted >= f.maxGlobal {
			break
		}
		report.FetchedFeeds++
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed.URL, nil)
		if err != nil {
			report.FeedErrors[feed.ID] = err.Error()
			_ = f.store.UpdateRSSFeedStatus(ctx, feed.ID, "error", err.Error())
			continue
		}
		req.Header.Set("User-Agent", "QiuQiuFootballCompanion/2.0 (+https://github.com/weiz98417-crypto/qiuqiu)")
		resp, err := f.httpClient.Do(req)
		if err != nil {
			report.FeedErrors[feed.ID] = err.Error()
			_ = f.store.UpdateRSSFeedStatus(ctx, feed.ID, "error", err.Error())
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg := fmt.Sprintf("http %d", resp.StatusCode)
			if readErr != nil {
				msg = readErr.Error()
			}
			report.FeedErrors[feed.ID] = msg
			_ = f.store.UpdateRSSFeedStatus(ctx, feed.ID, "error", msg)
			continue
		}

		items, pErr := ParseRSSXML(body, now, f.maxPerFeed)
		if pErr != nil {
			report.FeedErrors[feed.ID] = pErr.Error()
			_ = f.store.UpdateRSSFeedStatus(ctx, feed.ID, "error", pErr.Error())
			continue
		}

		for _, it := range items {
			if globalInserted >= f.maxGlobal {
				break
			}
			pub := parseRSSDate(it.PubDate)
			if pub.IsZero() {
				pub = now
			}
			summary := it.Description
			if summary == "" {
				summary = it.Title
			}
			if f.summarizer != nil {
				if zh, sErr := f.summarizer.SummarizeNewsZH(ctx, it.Title, it.Description); sErr == nil && strings.TrimSpace(zh) != "" {
					summary = strings.TrimSpace(zh)
				}
			}
			var leagueTags []string
			if ent := MatchEntityInText(entities, it.Title+" "+it.Description+" "+summary); ent != nil && ent.League != "" {
				leagueTags = append(leagueTags, ent.League)
			}
			var vec []float32
			if f.store.embedder != nil {
				if v, eErr := f.store.embedder.Embed(ctx, it.Title+"\n"+summary); eErr == nil && len(v) == EmbedDim {
					vec = v
				}
			}
			inserted, iErr := f.store.InsertNewsItem(ctx, NewsItem{
				SourceFeed:     feed.ID,
				URL:            it.Link,
				URLHash:        sha256Hex(it.Link),
				Title:          it.Title,
				TitleHash:      sha256Hex(it.Title),
				SummaryZH:      summary,
				LeagueTags:     leagueTags,
				PublishedAt:    pub,
				Embedding:      vec,
				EmbeddingModel: f.store.embedModel,
			})
			if iErr != nil {
				report.Skipped++
				continue
			}
			if inserted {
				report.Inserted++
				globalInserted++
			} else {
				report.Skipped++
			}
		}
		_ = f.store.UpdateRSSFeedStatus(ctx, feed.ID, "ok", "")
	}

	if pruned, pErr := f.store.PruneOldNews(ctx); pErr == nil {
		report.Pruned = pruned
	}
	if len(report.FeedErrors) == 0 {
		report.FeedErrors = nil
	}
	return report, nil
}
