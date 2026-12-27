package services

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	gameImagesDir = "data/game_images"
	steamCDNURL   = "https://steamcdn-a.akamaihd.net/steam/apps"

	// ImageRetryDelay is how long a failed image download is not repeated.
	// Without it every request for the image would wait for Steam again.
	ImageRetryDelay = 10 * time.Minute
)

// ImageCacheService handles caching of game images locally
type ImageCacheService struct {
	httpClient *http.Client
	baseDir    string

	mu      sync.Mutex
	retryAt map[int]time.Time // app ID -> earliest next download after a failure
}

// NewImageCacheService creates a new image cache service
func NewImageCacheService() *ImageCacheService {
	svc := &ImageCacheService{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		baseDir: gameImagesDir,
	}

	// Ensure the images directory exists at startup
	if err := svc.ensureDir(); err != nil {
		log.Printf("Warning: Could not create game images directory: %v", err)
	}

	return svc
}

// ensureDir creates the game images directory if it doesn't exist
func (s *ImageCacheService) ensureDir() error {
	return os.MkdirAll(s.baseDir, 0755)
}

// GetImagePath returns the local file path for a game's header image
func (s *ImageCacheService) GetImagePath(appID int) string {
	return filepath.Join(s.baseDir, fmt.Sprintf("%d.jpg", appID))
}

// HasImage checks if an image is already cached locally
func (s *ImageCacheService) HasImage(appID int) bool {
	path := s.GetImagePath(appID)
	_, err := os.Stat(path)
	return err == nil
}

// GetLocalImageURL returns the URL path for serving the cached image
// This is the path that will be used by the frontend
func (s *ImageCacheService) GetLocalImageURL(appID int) string {
	return fmt.Sprintf("/api/v1/games/images/%d.jpg", appID)
}

// GetSteamImageURL returns the original Steam CDN URL for a game's header image
func (s *ImageCacheService) GetSteamImageURL(appID int) string {
	return fmt.Sprintf("%s/%d/header.jpg", steamCDNURL, appID)
}

// CacheImage downloads and caches a game's header image from the CDN path that
// follows from the app ID. After a failure it is not tried again for
// ImageRetryDelay. Returns true if the image is cached.
func (s *ImageCacheService) CacheImage(appID int) bool {
	if s.HasImage(appID) {
		return true
	}
	if s.failedRecently(appID) {
		return false
	}
	ok := s.download(appID, s.GetSteamImageURL(appID))
	s.recordResult(appID, ok)
	return ok
}

// CacheImageAsync downloads and caches a game's header image asynchronously
func (s *ImageCacheService) CacheImageAsync(appID int) {
	go func() {
		s.CacheImage(appID)
	}()
}

// CacheImageFromURL downloads and caches a game's header image from a specific URL
// This is useful for newer Steam games that use the new CDN with hash-based URLs
func (s *ImageCacheService) CacheImageFromURL(appID int, imageURL string) bool {
	return s.HasImage(appID) || s.download(appID, imageURL)
}

// download stores the image at imageURL as the cached image of a game. The
// file appears under its final name only when it is complete: browsers keep
// what they get for a day, so a half-written image must never be served.
func (s *ImageCacheService) download(appID int, imageURL string) bool {
	if err := s.ensureDir(); err != nil {
		log.Printf("Failed to create image cache directory: %v", err)
		return false
	}

	resp, err := s.httpClient.Get(imageURL)
	if err != nil {
		log.Printf("Failed to download image for game %d from %s: %v", appID, imageURL, err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("Failed to download image for game %d from %s: HTTP %d", appID, imageURL, resp.StatusCode)
		return false
	}

	file, err := os.CreateTemp(s.baseDir, fmt.Sprintf("%d-*.tmp", appID))
	if err != nil {
		log.Printf("Failed to create image file for game %d: %v", appID, err)
		return false
	}
	_, err = io.Copy(file, resp.Body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), s.GetImagePath(appID))
	}
	if err != nil {
		log.Printf("Failed to save image for game %d: %v", appID, err)
		os.Remove(file.Name())
		return false
	}
	return true
}

func (s *ImageCacheService) failedRecently(appID int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.retryAt[appID])
}

func (s *ImageCacheService) recordResult(appID int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok {
		delete(s.retryAt, appID)
		return
	}
	if s.retryAt == nil {
		s.retryAt = make(map[int]time.Time)
	}
	s.retryAt[appID] = time.Now().Add(ImageRetryDelay)
}

// CacheImageFromURLAsync downloads and caches a game's header image from a specific URL asynchronously
func (s *ImageCacheService) CacheImageFromURLAsync(appID int, imageURL string) {
	go func() {
		s.CacheImageFromURL(appID, imageURL)
	}()
}

// GetBaseDir returns the base directory for cached images
func (s *ImageCacheService) GetBaseDir() string {
	return s.baseDir
}
