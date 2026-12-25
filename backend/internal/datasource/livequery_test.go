package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsBlockedByActiveMatchPreventsSpoilers(t *testing.T) {
	guard := ActiveMatchGuard{
		MatchID:  "test",
		HomeTeam: "德国",
		AwayTeam: "西班牙",
		InPlay:   true,
	}
	if !IsBlockedByActiveMatch("德国对西班牙现在几比几？", guard) {
		t.Fatal("must block live query mentioning both active teams")
	}
	if !IsBlockedByActiveMatch("德国队现在比分多少", guard) {
		t.Fatal("must block live score query for active team")
	}
	if IsBlockedByActiveMatch("英超积分榜阿森纳排第几", guard) {
		t.Fatal("must allow other league standings query")
	}
	if IsBlockedByActiveMatch("德国对西班牙现在几比几", ActiveMatchGuard{MatchID: "lounge", InPlay: false}) {
		t.Fatal("lounge mode must not block")
	}
}

func TestQueryStandingsAndCache(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Auth-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"standings":[{"type":"TOTAL","table":[{"position":1,"team":{"shortName":"Arsenal"},"playedGames":17,"points":40,"goalDifference":22},{"position":2,"team":{"shortName":"Liverpool"},"playedGames":17,"points":38,"goalDifference":19}]}]}`))
	}))
	defer srv.Close()

	q := NewLiveFootballQuerier("tok", "123")
	q.fdBaseURL = srv.URL

	res1, err := q.QueryStandings(context.Background(), "英超", "PL")
	if err != nil {
		t.Fatalf("QueryStandings 1: %v", err)
	}
	if res1.Cached || !strings.Contains(res1.Summary, "Arsenal") || calls != 1 {
		t.Fatalf("unexpected res1=%+v calls=%d", res1, calls)
	}

	res2, err := q.QueryStandings(context.Background(), "英超", "PL")
	if err != nil {
		t.Fatalf("QueryStandings 2: %v", err)
	}
	if !res2.Cached || calls != 1 {
		t.Fatalf("expected cache hit on 2nd call, res2=%+v calls=%d", res2, calls)
	}
}
