package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const youtubeSearchFixture = `{
 "contents": {
  "twoColumnSearchResultsRenderer": {
   "primaryContents": {
    "sectionListRenderer": {
     "contents": [
      {
       "itemSectionRenderer": {
        "contents": [
         {
          "musicResponsiveListItemRenderer": {
           "playlistItemData": {
            "videoId": "xtxjm7ciwmc"
           },
           "flexColumns": [
            {
             "musicResponsiveListItemFlexColumnRenderer": {
              "text": {
               "runs": [
                {
                 "text": "Группа крови"
                }
               ]
              }
             }
            },
            {
             "musicResponsiveListItemFlexColumnRenderer": {
              "text": {
               "runs": [
                {
                 "text": "Кино",
                 "navigationEndpoint": {
                  "browseEndpoint": {
                   "browseId": "UC123"
                  }
                 }
                },
                {
                 "text": " • "
                },
                {
                 "text": "3:45"
                }
               ]
              }
             }
            }
           ],
           "fixedColumns": [
            {
             "musicResponsiveListItemFixedColumnRenderer": {
              "text": {
               "simpleText": "3:45"
              }
             }
            }
           ]
          }
         },
         {
          "musicResponsiveListItemRenderer": {
           "playlistItemData": {
            "videoId": "EByofhvVRco"
           },
           "flexColumns": [
            {
             "musicResponsiveListItemFlexColumnRenderer": {
              "text": {
               "simpleText": "Звезда по имени Солнце"
              }
             }
            },
            {
             "musicResponsiveListItemFlexColumnRenderer": {
              "text": {
               "runs": [
                {
                 "text": "Кино",
                 "navigationEndpoint": {
                  "browseEndpoint": {
                   "browseId": "UC123"
                  }
                 }
                },
                {
                 "text": " • "
                },
                {
                 "text": "4:10"
                }
               ]
              }
             }
            }
           ],
           "fixedColumns": [
            {
             "musicResponsiveListItemFixedColumnRenderer": {
              "text": {
               "simpleText": "4:10"
              }
             }
            }
           ]
          }
         },
         {
          "musicResponsiveListItemRenderer": {
           "playlistItemData": {
            "videoId": "bad"
           },
           "flexColumns": [
            {
             "musicResponsiveListItemFlexColumnRenderer": {
              "text": {
               "simpleText": "bad"
              }
             }
            }
           ]
          }
         }
        ]
       }
      }
     ]
    }
   }
  }
 }
}`

func TestYouTubeSearchParse(t *testing.T) {
	var doc map[string]any
	if json.Unmarshal([]byte(youtubeSearchFixture), &doc) != nil {
		t.Fatal("fixture")
	}
	items := parseYouTubeSearchItems(doc, 5)
	if len(items) != 2 {
		t.Fatalf("items=%v", items)
	}
	if items[0].ID != "xtxjm7ciwmc" || items[0].Title != "Группа крови" || items[0].Artist != "Кино" || items[0].Duration != 225000 || items[0].URL != "https://music.youtube.com/watch?v=xtxjm7ciwmc" {
		t.Fatalf("first item: %+v", items[0])
	}
	if items[1].ID != "EByofhvVRco" || items[1].Title != "Звезда по имени Солнце" || items[1].Duration != 250000 {
		t.Fatalf("second item: %+v", items[1])
	}
}

func TestYouTubeSearchHTTPAndRateLimit(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/youtubei/v1/search" || r.Method != "POST" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		if json.Unmarshal(raw, &body) != nil || body["query"] != "кино" || body["params"] != youtubeSearchParams {
			t.Fatalf("bad body: %s", raw)
		}
		c := ytMap(body, "context", "client")
		if ytStr(ytMap(c, "clientName")) != "WEB_REMIX" {
			t.Fatalf("bad client: %v", c)
		}
		io.WriteString(w, youtubeSearchFixture)
	}))
	defer srv.Close()
	svc := newYouTubeService()
	svc.base = srv.URL
	svc.client = srv.Client()
	out, status, code := svc.search(context.Background(), "кино")
	if status != 200 || code != "" || len(out.Items) != 2 || out.Mode != "youtube_music" || out.Provider != "youtube" {
		t.Fatalf("status=%d code=%s out=%+v", status, code, out)
	}
	if _, _, _ = svc.search(context.Background(), "Кино"); atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("search cache not used: calls=%d", calls)
	}
	limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(429)
	}))
	defer limited.Close()
	svc2 := newYouTubeService()
	svc2.base = limited.URL
	svc2.client = limited.Client()
	if _, status, code = svc2.search(context.Background(), "q"); status != 429 || code != "youtube_rate_limited" {
		t.Fatalf("status=%d code=%s", status, code)
	}
	before := atomic.LoadInt32(&calls)
	if _, status, code = svc2.search(context.Background(), "q2"); status != 429 || code != "youtube_rate_limited" || atomic.LoadInt32(&calls) != before {
		t.Fatalf("rate limit not remembered: status=%d code=%s", status, code)
	}
}

func TestYouTubeAudioURLValidation(t *testing.T) {
	valid := "https://rr2---sn-4g5ednkl.googlevideo.com/videoplayback?expire=1&sig=abc%2Fd&sparams=expire,sig"
	if !validYouTubeAudioURL(valid) {
		t.Fatal("valid googlevideo URL rejected")
	}
	for _, s := range []string{
		"http://rr2---sn-4g5ednkl.googlevideo.com/a",
		"https://evil.example.com/a",
		"https://googlevideo.com.evil.example/a",
		"https://user:pass@rr1.googlevideo.com/a",
		"https://rr1.googlevideo.com/../a",
		"https://rr1.googlevideo.com/a#frag",
		"https://rr1.googlevideo.com/a?x=1 2",
		"",
	} {
		if validYouTubeAudioURL(s) {
			t.Fatal("accepted", s)
		}
	}
}

func TestYouTubeStreamAndAPI(t *testing.T) {
	c := testCore(t)
	svc := newYouTubeService()
	svc.searchFn = func(ctx context.Context, q string) ([]youtubeItem, error) {
		if q != "кино" {
			t.Fatalf("query=%q", q)
		}
		return []youtubeItem{{ID: "xtxjm7ciwmc", Title: "Группа крови", Artist: "Кино", Duration: 225000, URL: "https://music.youtube.com/watch?v=xtxjm7ciwmc"}}, nil
	}
	streamCalls := 0
	svc.streamFn = func(ctx context.Context, id string) (string, string, error) {
		if id != "xtxjm7ciwmc" {
			t.Fatalf("id=%s", id)
		}
		streamCalls++
		return "https://rr2---sn-4g5ednkl.googlevideo.com/videoplayback?expire=1&sig=abc", "audio/mp4", nil
	}
	mux := http.NewServeMux()
	c.registerYouTubeWith(mux, svc)
	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+c.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := send("POST", "/v1/youtube/search", `{"query":"кино"}`); w.Code != 200 || !strings.Contains(w.Body.String(), "xtxjm7ciwmc") {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	if w := send("POST", "/v1/youtube/search", `{"query":""}`); w.Code != 400 {
		t.Fatalf("empty query: %d", w.Code)
	}
	if w := send("GET", "/v1/youtube/stream/xtxjm7ciwmc", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"mime":"audio/mp4"`) || !strings.Contains(w.Body.String(), "googlevideo.com") {
		t.Fatalf("stream: %d %s", w.Code, w.Body.String())
	}
	if w := send("GET", "/v1/youtube/stream/bad", ""); w.Code != 400 {
		t.Fatalf("bad id: %d", w.Code)
	}
	if w := send("GET", "/v1/youtube/stream/xtxjm7ciwmc?refresh=1", ""); w.Code != 200 || streamCalls != 2 {
		t.Fatalf("refresh: %d calls=%d", w.Code, streamCalls)
	}
	// Voice helper strips the explicit source words and returns title/artist.
	kind, id, title := c.youtubeByVoice(context.Background(), "на ютубе кино")
	if kind != "youtube" || id != "xtxjm7ciwmc" || title != "Группа крови — Кино" {
		t.Fatalf("voice: %s %s %s", kind, id, title)
	}
}

func TestJobRequestYouTubePlay(t *testing.T) {
	if !(jobRequest{Operation: "youtube_play", YouTubeID: "xtxjm7ciwmc"}).valid() {
		t.Fatal("valid youtube_play refused")
	}
	for _, p := range []jobRequest{
		{Operation: "youtube_play", YouTubeID: "bad"},
		{Operation: "youtube_play"},
		{Operation: "radio_play", YouTubeID: "xtxjm7ciwmc", RadioID: "a"},
		{Operation: "youtube_play", YouTubeID: "xtxjm7ciwmc", SoundCloudID: "123"},
	} {
		if p.valid() {
			t.Fatalf("invalid youtube job accepted: %+v", p)
		}
	}
}
