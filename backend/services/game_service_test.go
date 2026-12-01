package services

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

// newStubGameService returns a GameService whose Steam calls go to handler.
func newStubGameService(t *testing.T, handler http.Handler, cacheRepo *repository.GameCacheRepository) *GameService {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	s := NewGameService(&config.Config{}, nil, cacheRepo, nil, nil, nil)
	s.storeAPIURL = srv.URL + "/api"
	s.storeBrowseURL = srv.URL + "/IStoreBrowseService/GetItems/v1/"
	return s
}

func jsonHandler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		_, _ = w.Write([]byte(body))
	}
}

// redirectToHTML mimics Steam answering a retired endpoint: 302 to the store
// front page, which is HTML.
func redirectToHTML(mux *http.ServeMux, path string) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusFound)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write([]byte("<!DOCTYPE html><html></html>"))
	})
}

func TestFetchGameReviewScore(t *testing.T) {
	const getItems = "/IStoreBrowseService/GetItems/v1/"

	t.Run("percent positive", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc(getItems, func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.URL.Query().Get("input_json"), `"appid":730`) ||
				!strings.Contains(r.URL.Query().Get("input_json"), `"include_reviews":true`) {
				t.Errorf("unexpected input_json %q", r.URL.Query().Get("input_json"))
			}
			jsonHandler(`{"response":{"store_items":[{"appid":730,"success":1,
				"reviews":{"summary_filtered":{"review_count":10015736,"percent_positive":85,"review_score":8}}}]}}`)(w, r)
		})
		score, err := newStubGameService(t, mux, nil).fetchGameReviewScore(730)
		if err != nil || score != 85 {
			t.Fatalf("got %d, %v; want 85, nil", score, err)
		}
	})

	t.Run("too few reviews", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc(getItems, jsonHandler(`{"response":{"store_items":[{"appid":1,"success":1,
			"reviews":{"summary_filtered":{"review_count":9,"percent_positive":100}}}]}}`))
		score, err := newStubGameService(t, mux, nil).fetchGameReviewScore(1)
		if err != nil || score != -1 {
			t.Fatalf("got %d, %v; want -1, nil", score, err)
		}
	})

	t.Run("no reviews block", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc(getItems, jsonHandler(`{"response":{"store_items":[{"appid":1,"success":1}]}}`))
		score, err := newStubGameService(t, mux, nil).fetchGameReviewScore(1)
		if err != nil || score != -1 {
			t.Fatalf("got %d, %v; want -1, nil", score, err)
		}
	})

	errorCases := []struct {
		name    string
		mux     func() *http.ServeMux
		wantErr string
	}{
		{"redirect to HTML", func() *http.ServeMux {
			mux := http.NewServeMux()
			redirectToHTML(mux, getItems)
			return mux
		}, "unexpected status 302"},
		{"HTML with 200", func() *http.ServeMux {
			mux := http.NewServeMux()
			mux.HandleFunc(getItems, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<html></html>"))
			})
			return mux
		}, "unexpected content type"},
		{"unknown app", func() *http.ServeMux {
			mux := http.NewServeMux()
			mux.HandleFunc(getItems, jsonHandler(`{"response":{"store_items":[{"appid":0,"success":15}]}}`))
			return mux
		}, "no item"},
		{"unsuccessful item", func() *http.ServeMux {
			mux := http.NewServeMux()
			mux.HandleFunc(getItems, jsonHandler(`{"response":{"store_items":[{"appid":1,"success":15}]}}`))
			return mux
		}, "success=15"},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newStubGameService(t, tc.mux(), nil).fetchGameReviewScore(1)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got err %v; want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// A failed review fetch must not overwrite a known score with -1.
func TestFetchGameCategoriesFromStoreKeepsCachedReviewScore(t *testing.T) {
	if err := database.Init(database.Config{
		Type:       database.DBTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "test.db"),
	}); err != nil {
		t.Fatalf("database.Init: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	repo := repository.NewGameCacheRepository()
	if err := repo.Upsert(4183130, "WE'RE ALL IN!", []string{"Multi-player"}, &repository.GamePriceInfo{ReviewScore: 86}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/appdetails", jsonHandler(`{"4183130":{"success":true,"data":{"name":"WE'RE ALL IN!","categories":[{"description":"Multi-player"}]}}}`))
	redirectToHTML(mux, "/IStoreBrowseService/GetItems/v1/")
	s := newStubGameService(t, mux, repo)

	data, err := s.fetchGameCategoriesFromStore(4183130)
	if err != nil {
		t.Fatalf("fetchGameCategoriesFromStore: %v", err)
	}
	if data.ReviewScore != 86 {
		t.Fatalf("ReviewScore = %d; want cached 86", data.ReviewScore)
	}

	// Without a cache entry the score stays unknown (-1).
	if got := s.reviewScoreFallback(4183130 + 1); got != -1 {
		t.Fatalf("reviewScoreFallback = %d; want -1 without cache", got)
	}
}
