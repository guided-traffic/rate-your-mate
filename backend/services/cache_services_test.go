package services

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
	"time"
)

// imageServer serves body with status and counts requests per original host+path.
type imageServer struct {
	status int
	body   string
	hits   atomic.Int32
	last   atomic.Value
}

func (s *imageServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.hits.Add(1)
	s.last.Store(r.Header.Get("X-Original-Host") + r.URL.Path)
	w.WriteHeader(s.status)
	_, _ = w.Write([]byte(s.body))
}

func newImageCache(t *testing.T, srv *imageServer) *ImageCacheService {
	t.Helper()
	return &ImageCacheService{httpClient: stubClient(t, srv), baseDir: filepath.Join(t.TempDir(), "game_images")}
}

func TestImageCachePaths(t *testing.T) {
	s := &ImageCacheService{baseDir: "data/game_images"}
	if got := s.GetImagePath(730); got != filepath.Join("data", "game_images", "730.jpg") {
		t.Fatalf("GetImagePath = %s", got)
	}
	if got := s.GetLocalImageURL(730); got != "/api/v1/games/images/730.jpg" {
		t.Fatalf("GetLocalImageURL = %s", got)
	}
	if got := s.GetSteamImageURL(730); got != "https://steamcdn-a.akamaihd.net/steam/apps/730/header.jpg" {
		t.Fatalf("GetSteamImageURL = %s", got)
	}
	if s.GetBaseDir() != "data/game_images" {
		t.Fatalf("GetBaseDir = %s", s.GetBaseDir())
	}
}

func TestCacheImage(t *testing.T) {
	srv := &imageServer{status: http.StatusOK, body: "JPEG"}
	s := newImageCache(t, srv)

	if s.HasImage(730) {
		t.Fatal("image cached before download")
	}
	if !s.CacheImage(730) {
		t.Fatal("CacheImage failed")
	}
	if got, _ := srv.last.Load().(string); got != "steamcdn-a.akamaihd.net/steam/apps/730/header.jpg" {
		t.Fatalf("downloaded from %s", got)
	}
	if data, err := os.ReadFile(s.GetImagePath(730)); err != nil || string(data) != "JPEG" {
		t.Fatalf("cached file = %q, %v", data, err)
	}

	// Cached images are not downloaded again.
	if !s.CacheImage(730) || !s.CacheImageFromURL(730, "https://cdn.example/other.jpg") || srv.hits.Load() != 1 {
		t.Fatalf("second call downloaded again: %d requests", srv.hits.Load())
	}
}

func TestCacheImageFromURL(t *testing.T) {
	srv := &imageServer{status: http.StatusOK, body: "NEWCDN"}
	s := newImageCache(t, srv)

	if !s.CacheImageFromURL(2000, "https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/2000/abc/header.jpg") {
		t.Fatal("CacheImageFromURL failed")
	}
	if got, _ := srv.last.Load().(string); got != "shared.akamai.steamstatic.com/store_item_assets/steam/apps/2000/abc/header.jpg" {
		t.Fatalf("downloaded from %s", got)
	}
	if data, _ := os.ReadFile(s.GetImagePath(2000)); string(data) != "NEWCDN" {
		t.Fatalf("cached file = %q", data)
	}
}

func TestCacheImageFailuresLeaveNoFile(t *testing.T) {
	srv := &imageServer{status: http.StatusNotFound, body: "<html>not found</html>"}
	s := newImageCache(t, srv)

	if s.CacheImage(1) || s.CacheImageFromURL(2, "https://cdn.example/2.jpg") {
		t.Fatal("download of a 404 reported success")
	}
	if s.HasImage(1) || s.HasImage(2) {
		t.Fatal("error page cached as image")
	}

	// An unusable cache directory fails without a request.
	blocked := &ImageCacheService{httpClient: stubClient(t, srv), baseDir: unwritableDir}
	before := srv.hits.Load()
	if blocked.CacheImage(3) || blocked.CacheImageFromURL(3, "https://cdn.example/3.jpg") || srv.hits.Load() != before {
		t.Fatal("download attempted without a cache directory")
	}
}

func TestCacheImageWaitsAfterFailure(t *testing.T) {
	srv := &imageServer{status: http.StatusNotFound}
	s := newImageCache(t, srv)

	if s.CacheImage(1) || s.CacheImage(1) || srv.hits.Load() != 1 {
		t.Fatalf("failed download repeated: %d requests", srv.hits.Load())
	}
	if s.CacheImage(2) || srv.hits.Load() != 2 {
		t.Fatal("failure of one game blocked another")
	}

	// The URL from the store is a new chance and is tried at once.
	srv.status = http.StatusOK
	srv.body = "JPEG"
	if !s.CacheImageFromURL(1, "https://cdn.example/1.jpg") || !s.CacheImage(1) {
		t.Fatal("image not repaired by the store URL")
	}

	s.retryAt[2] = time.Now().Add(-time.Second)
	if !s.CacheImage(2) {
		t.Fatal("no new attempt after the delay")
	}
}

// Browsers keep an image for a day, so a half-written one must never be visible.
func TestCacheImageAppearsOnlyWhenComplete(t *testing.T) {
	const appID = 730
	var s *ImageCacheService
	s = &ImageCacheService{baseDir: t.TempDir(), httpClient: stubClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("HALF"))
		w.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
		if s.HasImage(appID) {
			t.Error("image visible during the download")
		}
	}))}

	if s.CacheImage(appID) || s.HasImage(appID) {
		t.Fatal("truncated download was cached")
	}
	if left, _ := os.ReadDir(s.baseDir); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func newAvatarCache(t *testing.T, srv *imageServer) *AvatarCacheService {
	t.Helper()
	return &AvatarCacheService{httpClient: stubClient(t, srv), baseDir: t.TempDir(), backendURL: "https://rym.test"}
}

func TestAvatarFilenames(t *testing.T) {
	s := &AvatarCacheService{baseDir: "data/avatars", backendURL: "https://rym.test"}
	a := s.GetAvatarFilename("76561198000000001", "https://avatars.steamstatic.com/a_full.jpg")
	b := s.GetAvatarFilename("76561198000000001", "https://avatars.steamstatic.com/b_full.jpg")
	if a == b || a != s.GetAvatarFilename("76561198000000001", "https://avatars.steamstatic.com/a_full.jpg") {
		t.Fatalf("filenames not a stable function of the URL: %s / %s", a, b)
	}
	if filepath.Ext(a) != ".jpg" || a[:18] != "76561198000000001_" || len(a) != 18+32+4 {
		t.Fatalf("jpg filename = %s", a)
	}
	if svg := s.GetAvatarFilename("76561198000000001", "https://api.dicebear.com/7.x/pixel-art/svg?seed=x"); filepath.Ext(svg) != ".svg" {
		t.Fatalf("dicebear filename = %s", svg)
	}
	if got := s.GetLocalAvatarURL("76561198000000001", "https://avatars.steamstatic.com/a_full.jpg"); got != "https://rym.test/api/v1/avatars/"+a {
		t.Fatalf("local URL = %s", got)
	}
}

// The constructors create their cache directories relative to the working
// directory, which is data/ in the container.
func TestCacheConstructors(t *testing.T) {
	t.Chdir(t.TempDir())

	avatars := NewAvatarCacheService("https://rym.test/")
	if avatars.GetBaseDir() != "data/avatars" {
		t.Fatalf("avatar dir = %s", avatars.GetBaseDir())
	}
	// A trailing slash on BACKEND_URL does not produce a double slash.
	if got := avatars.GetLocalAvatarURL("1", "u"); got != "https://rym.test/api/v1/avatars/"+avatars.GetAvatarFilename("1", "u") {
		t.Fatalf("local URL = %s", got)
	}
	images := NewImageCacheService()
	for _, dir := range []string{avatars.GetBaseDir(), images.GetBaseDir()} {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Fatalf("%s not created: %v", dir, err)
		}
	}
}

func TestCacheAvatar(t *testing.T) {
	srv := &imageServer{status: http.StatusOK, body: "AVATAR"}
	s := newAvatarCache(t, srv)
	const id = "76561198000000001"
	src := "https://avatars.steamstatic.com/abc_full.jpg"

	got := s.CacheAvatar(id, src)
	if got != s.GetLocalAvatarURL(id, src) {
		t.Fatalf("CacheAvatar = %s", got)
	}
	file := s.GetAvatarFilename(id, src)
	if !s.HasAvatarFile(file) || !s.HasAvatar(id, src) {
		t.Fatal("avatar not on disk")
	}
	if data, _ := os.ReadFile(s.GetAvatarByFilename(file)); string(data) != "AVATAR" {
		t.Fatalf("cached avatar = %q", data)
	}
	if s.CacheAvatar(id, src) != got || srv.hits.Load() != 1 {
		t.Fatalf("cached avatar downloaded again: %d requests", srv.hits.Load())
	}
	if s.CacheAvatar(id, "") != "" {
		t.Fatal("empty URL produced a URL")
	}
}

func TestCacheAvatarFallsBackToSourceURL(t *testing.T) {
	srv := &imageServer{status: http.StatusInternalServerError}
	s := newAvatarCache(t, srv)
	src := "https://avatars.steamstatic.com/abc_full.jpg"

	if got := s.CacheAvatar("76561198000000001", src); got != src {
		t.Fatalf("CacheAvatar = %s, want the Steam URL", got)
	}
	if s.HasAvatar("76561198000000001", src) {
		t.Fatal("failed download left a file")
	}
}

func TestCleanupOldAvatars(t *testing.T) {
	s := newAvatarCache(t, &imageServer{status: http.StatusOK})
	files := []string{
		"76561198000000001_old1.jpg",
		"76561198000000001_old2.svg",
		"76561198000000001_current.jpg",
		"76561198000000002_other.jpg",
		"765611980000000011_lookalike.jpg",
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(s.GetBaseDir(), f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s.CleanupOldAvatars("76561198000000001", "76561198000000001_current.jpg")

	entries, err := os.ReadDir(s.GetBaseDir())
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	sort.Strings(left)
	want := []string{"765611980000000011_lookalike.jpg", "76561198000000001_current.jpg", "76561198000000002_other.jpg"}
	if len(left) != len(want) {
		t.Fatalf("left = %v, want %v", left, want)
	}
	for i := range want {
		if left[i] != want[i] {
			t.Fatalf("left = %v, want %v", left, want)
		}
	}
}

func TestGameMetadataService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game_metadata.json")
	if err := os.WriteFile(path, []byte(`{"730":{"max_players":10,"notes":"5v5"},"440":{"max_players":24}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewGameMetadataService(path)
	if s.GetMaxPlayers(730) != 10 || s.GetMaxPlayers(440) != 24 || s.GetMaxPlayers(1) != 0 {
		t.Fatalf("max players: 730=%d 440=%d 1=%d", s.GetMaxPlayers(730), s.GetMaxPlayers(440), s.GetMaxPlayers(1))
	}
	if m := s.GetMetadata(730); m == nil || m.Notes != "5v5" {
		t.Fatalf("metadata = %+v", m)
	}

	if err := os.WriteFile(path, []byte(`{"730":{"max_players":12}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.Reload()
	if s.GetMaxPlayers(730) != 12 || s.GetMaxPlayers(440) != 0 {
		t.Fatalf("after reload: 730=%d 440=%d", s.GetMaxPlayers(730), s.GetMaxPlayers(440))
	}

	// A broken file keeps the last good data.
	if err := os.WriteFile(path, []byte(`{"730":`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.Reload()
	if s.GetMaxPlayers(730) != 12 {
		t.Fatalf("broken file replaced metadata: %d", s.GetMaxPlayers(730))
	}

	if NewGameMetadataService(filepath.Join(t.TempDir(), "missing.json")).GetMaxPlayers(730) != 0 {
		t.Fatal("missing file produced metadata")
	}
}

func TestIntToString(t *testing.T) {
	for in, want := range map[int]string{0: "0", 7: "7", 730: "730", -42: "-42", 2147483647: "2147483647"} {
		if got := intToString(in); got != want {
			t.Errorf("intToString(%d) = %q, want %q", in, got, want)
		}
	}
}
