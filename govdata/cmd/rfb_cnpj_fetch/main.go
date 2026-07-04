package main

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"github.com/cavaliergopher/grab/v3"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Minimal fetcher for RFB public CNPJ data:
//   - Nextcloud WebDAV share (--nextcloud-share): lists latest dated folder, picks first matching ZIP.
//   - Direct ZIP URL (--zip): downloads with optional Basic Auth (--zip-user/--zip-pass).
//   - HTML page scraping (--page): legacy fallback.

func main() {
	var (
		pageURL    = flag.String("page", defaultRFBPageURL, "HTML page URL to scrape for .zip links (optional if --zip or --nextcloud-share is provided)")
		zipURL     = flag.String("zip", "", "Direct ZIP URL to download")
		ncShare    = flag.String("nextcloud-share", defaultNCShare, "Nextcloud public share URL (e.g. https://host/index.php/s/TOKEN)")
		zipUser    = flag.String("zip-user", "", "Basic-auth username for ZIP download (Nextcloud: share token)")
		zipPass    = flag.String("zip-pass", "", "Basic-auth password for ZIP download (Nextcloud: leave empty)")
		targetRe   = flag.String("target", "(?i)(empresa|estabele|socio)", "Regex to select the file inside the ZIP")
		zipPickRe  = flag.String("zip-pick", "(?i)(empresas|estabelecimentos|socios)", "Regex to pick which ZIP link to download from the page (only used with --page or --nextcloud-share)")
		maxLines   = flag.Int("lines", 10, "Number of lines to extract")
		outDir     = flag.String("out", "docs/referencias/apis/rfb/samples", "Output directory (relative to repo root)")
		timeoutSec = flag.Int("timeout", 120, "HTTP timeout in seconds")
		shards     = flag.Int("shards", 8, "Number of parallel download shards (requires server Range support; falls back automatically)")
		retries    = flag.Int("retries", 8, "Max retries per request/shard")
	)
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeoutSec)*time.Second)
	defer cancel()

	pick, err := regexp.Compile(*zipPickRe)
	if err != nil {
		exitErr(fmt.Errorf("invalid --zip-pick regex: %w", err))
	}

	resolvedZipURL := *zipURL
	resolvedUser := *zipUser
	resolvedPass := *zipPass

	if resolvedZipURL == "" && *ncShare != "" {
		// Mode: Nextcloud WebDAV — discover latest folder and pick ZIP.
		token := ncShareToken(*ncShare)
		u, err := ncWebDAVPickZip(ctx, *ncShare, token, pick, time.Duration(*timeoutSec)*time.Second)
		if err != nil {
			exitErr(fmt.Errorf("nextcloud-share discovery failed: %w", err))
		}
		resolvedZipURL = u
		if resolvedUser == "" {
			resolvedUser = token
		}
	}

	if resolvedZipURL == "" && strings.TrimSpace(*pageURL) != "" {
		// Mode: legacy HTML scraping.
		u, err := findBestZipLink(ctx, *pageURL, pick)
		if err != nil {
			exitErr(err)
		}
		resolvedZipURL = u
	}

	if resolvedZipURL == "" {
		exitf("provide --zip, --nextcloud-share, or --page")
	}

	re, err := regexp.Compile(*targetRe)
	if err != nil {
		exitErr(fmt.Errorf("invalid --target regex: %w", err))
	}

	tmpZipPath, meta, err := downloadToTemp(ctx, resolvedZipURL, resolvedUser, resolvedPass, time.Duration(*timeoutSec)*time.Second, *shards, *retries)
	if err != nil {
		exitErr(err)
	}
	defer func() { _ = os.Remove(tmpZipPath) }()

	root, err := findRepoRoot()
	if err != nil {
		exitErr(err)
	}
	outAbs := filepath.Join(root, filepath.FromSlash(*outDir))
	if err := os.MkdirAll(outAbs, 0o755); err != nil {
		exitErr(err)
	}

	selectedName, lines, err := extractFirstLinesFromZip(tmpZipPath, re, *maxLines)
	if err != nil {
		exitErr(err)
	}

	baseSafe := sanitizeFileName(filepath.Base(selectedName))
	outFile := filepath.Join(outAbs, fmt.Sprintf("%s-top%d.txt", baseSafe, *maxLines))

	if err := os.WriteFile(outFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		exitErr(err)
	}

	infoFile := filepath.Join(outAbs, fmt.Sprintf("%s-download-info.txt", baseSafe))
	info := []string{
		"sourceZipURL=" + resolvedZipURL,
		"downloadedAt=" + time.Now().Format(time.RFC3339),
		"httpStatus=" + fmt.Sprintf("%d", meta.StatusCode),
		"contentType=" + meta.ContentType,
		"contentLength=" + fmt.Sprintf("%d", meta.ContentLength),
		"sha256=" + meta.SHA256,
		"zipSelectedFile=" + selectedName,
	}
	_ = os.WriteFile(infoFile, []byte(strings.Join(info, "\n")+"\n"), 0o644)

	fmt.Println("Wrote sample:", outFile)
	fmt.Println("Wrote info:", infoFile)
}

// defaultRFBPageURL: fallback HTML index (may be unreachable from some networks).
const defaultRFBPageURL = "http://200.152.38.155/CNPJ/"

// defaultNCShare: official Nextcloud share for RFB public CNPJ data (2026).
const defaultNCShare = "https://arquivos.receitafederal.gov.br/index.php/s/YggdBLfdninEJX9"

// ncShareToken extracts the share token from a Nextcloud share URL.
// e.g. https://host/index.php/s/TOKEN -> TOKEN
func ncShareToken(shareURL string) string {
	u, err := url.Parse(shareURL)
	if err != nil {
		return shareURL
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, p := range parts {
		if p == "s" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return shareURL
}

// davMultistatus is a minimal WebDAV PROPFIND response parser.
type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}
type davResponse struct {
	Href     string        `xml:"href"`
	Propstat []davPropstat `xml:"propstat"`
}
type davPropstat struct {
	Prop   davProp `xml:"prop"`
	Status string  `xml:"status"`
}
type davProp struct {
	ResourceType davResourceType `xml:"resourcetype"`
	ContentLen   int64           `xml:"getcontentlength"`
}
type davResourceType struct {
	Collection *struct{} `xml:"collection"`
}

// ncWebDAVPickZip lists the latest dated folder in the Nextcloud WebDAV share and
// returns the direct download URL of the ZIP best matching pickRe.
func ncWebDAVPickZip(ctx context.Context, shareBase, token string, pickRe *regexp.Regexp, timeout time.Duration) (string, error) {
	host := func() string {
		u, err := url.Parse(shareBase)
		if err != nil {
			return shareBase
		}
		return u.Scheme + "://" + u.Host
	}()
	davRoot := host + "/public.php/webdav/"
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(token+":"))

	propfind := func(path string) (davMultistatus, error) {
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", path, nil)
		if err != nil {
			return davMultistatus{}, err
		}
		req.Header.Set("Authorization", auth)
		req.Header.Set("Depth", "1")
		req.Header.Set("User-Agent", "govdata-schema-collector/1.0")
		client := &http.Client{Timeout: timeout}
		resp, err := client.Do(req)
		if err != nil {
			return davMultistatus{}, err
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 207 {
			return davMultistatus{}, fmt.Errorf("PROPFIND %s: HTTP %d", path, resp.StatusCode)
		}
		var ms davMultistatus
		if err := xml.Unmarshal(body, &ms); err != nil {
			return davMultistatus{}, fmt.Errorf("xml parse: %w", err)
		}
		return ms, nil
	}

	// Step 1: list root to find dated folders (YYYY-MM).
	ms, err := propfind(davRoot)
	if err != nil {
		return "", err
	}
	folderRe := regexp.MustCompile(`/(\d{4}-\d{2})/$`)
	var folders []string
	for _, r := range ms.Responses {
		if folderRe.MatchString(r.Href) {
			folders = append(folders, r.Href)
		}
	}
	if len(folders) == 0 {
		return "", errors.New("no dated folders found in WebDAV root")
	}
	sort.Strings(folders)
	latestFolder := folders[len(folders)-1]

	// Step 2: list latest folder to find ZIP files.
	latestURL := host + latestFolder
	ms2, err := propfind(latestURL)
	if err != nil {
		return "", err
	}

	var candidates []string
	for _, r := range ms2.Responses {
		href := r.Href
		if !strings.HasSuffix(strings.ToLower(href), ".zip") {
			continue
		}
		if pickRe != nil && !pickRe.MatchString(href) {
			continue
		}
		candidates = append(candidates, host+href)
	}
	if len(candidates) == 0 {
		// Fallback: any ZIP.
		for _, r := range ms2.Responses {
			if strings.HasSuffix(strings.ToLower(r.Href), ".zip") {
				candidates = append(candidates, host+r.Href)
			}
		}
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("no matching ZIP in folder %s", latestFolder)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return zipPriority(candidates[i]) < zipPriority(candidates[j])
	})
	chosen := candidates[0]
	fmt.Fprintf(os.Stderr, "nextcloud: picked %s\n", chosen)
	return chosen, nil
}

type downloadMeta struct {
	StatusCode    int
	ContentType   string
	ContentLength int64
	SHA256        string
}

func findBestZipLink(ctx context.Context, pageURL string, pick *regexp.Regexp) (string, error) {
	body, _, err := httpGetBytes(ctx, pageURL, 120*time.Second)
	if err != nil {
		return "", err
	}
	links, err := extractZipLinks(pageURL, string(body))
	if err != nil {
		return "", err
	}
	if len(links) == 0 {
		return "", fmt.Errorf("no .zip link found in page: %s", pageURL)
	}

	cand := make([]string, 0, len(links))
	for _, u := range links {
		if pick == nil || pick.MatchString(u) {
			cand = append(cand, u)
		}
	}
	if len(cand) == 0 {
		cand = links
	}

	sort.SliceStable(cand, func(i, j int) bool {
		ri := zipPriority(cand[i])
		rj := zipPriority(cand[j])
		if ri != rj {
			return ri < rj
		}
		return cand[i] < cand[j]
	})
	return cand[0], nil
}

func extractZipLinks(basePageURL, html string) ([]string, error) {
	base, err := url.Parse(basePageURL)
	if err != nil {
		return nil, fmt.Errorf("invalid page url: %w", err)
	}
	re := regexp.MustCompile(`(?i)(https?://[^"'\s>]+?\.zip|/[^"'\s>]+?\.zip|[^"'\s>]+?\.zip)`)
	matches := re.FindAllString(html, -1)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		m = strings.Trim(m, "\"'<> ")
		u, err := url.Parse(m)
		if err != nil {
			continue
		}
		abs := base.ResolveReference(u).String()
		if !strings.HasSuffix(strings.ToLower(abs), ".zip") {
			continue
		}
		if _, ok := seen[abs]; ok {
			continue
		}
		seen[abs] = struct{}{}
		out = append(out, abs)
	}
	sort.Strings(out)
	return out, nil
}

func zipPriority(u string) int {
	lu := strings.ToLower(u)
	switch {
	case strings.Contains(lu, "estabele"):
		return 1
	case strings.Contains(lu, "empresa"):
		return 2
	case strings.Contains(lu, "socio"):
		return 3
	default:
		return 100
	}
}

// downloadToTemp downloads rawURL to a deterministic cache path so that grab can
// resume interrupted downloads across multiple runs. The caller must remove the
// returned path when done.
func downloadToTemp(ctx context.Context, rawURL, user, pass string, timeout time.Duration, shards, retries int) (string, downloadMeta, error) {
	cacheDir := filepath.Join(os.TempDir(), "rfb-cnpj-cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", downloadMeta{}, err
	}
	// Deterministic name: sha256 of the URL (first 8 bytes = 16 hex chars).
	urlHash := sha256.Sum256([]byte(rawURL))
	destPath := filepath.Join(cacheDir, fmt.Sprintf("%x.zip", urlHash[:8]))
	fmt.Fprintf(os.Stderr, "cache path: %s\n", destPath)

	meta, err := grabDownloadToPath(ctx, rawURL, user, pass, destPath, timeout, shards, retries)
	if err != nil {
		// Keep the partial file so the next run can resume — do NOT delete.
		fmt.Fprintf(os.Stderr, "download interrupted – partial file kept for resume: %s\n", destPath)
		return "", downloadMeta{}, err
	}
	return destPath, meta, nil
}

type httpHeaderMeta struct {
	StatusCode    int
	ContentType   string
	ContentLength int64
}

func httpGetBytes(ctx context.Context, rawURL string, timeout time.Duration) ([]byte, httpHeaderMeta, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, httpHeaderMeta{}, err
	}
	req.Header.Set("User-Agent", "govdata-schema-collector/1.0")
	req.Header.Set("Accept", "*/*")

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, httpHeaderMeta{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, httpHeaderMeta{}, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		short := strings.TrimSpace(string(body))
		if len(short) > 300 {
			short = short[:300]
		}
		return nil, httpHeaderMeta{StatusCode: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), ContentLength: resp.ContentLength},
			fmt.Errorf("http %d for %s: %s", resp.StatusCode, rawURL, short)
	}

	return body, httpHeaderMeta{StatusCode: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), ContentLength: resp.ContentLength}, nil
}

func grabDownloadToPath(ctx context.Context, rawURL, user, pass, destPath string, timeout time.Duration, shards, retries int) (downloadMeta, error) {
	if shards < 1 {
		shards = 1
	}
	if retries < 0 {
		retries = 0
	}
	_ = shards
	_ = retries

	client := grab.NewClient()
	client.UserAgent = "govdata-schema-collector/1.0"
	client.HTTPClient = &http.Client{Timeout: timeout}

	req, err := grab.NewRequest(destPath, rawURL)
	if err != nil {
		return downloadMeta{}, err
	}
	req.HTTPRequest.Header.Set("User-Agent", "govdata-schema-collector/1.0")
	req.HTTPRequest.Header.Set("Accept", "*/*")
	if user != "" {
		creds := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		req.HTTPRequest.Header.Set("Authorization", "Basic "+creds)
	}
	req.NoStore = false
	req.SkipExisting = false
	req.NoResume = false
	req.BufferSize = 8 * 1024 * 1024

	resp := client.Do(req.WithContext(ctx))
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = resp.Cancel()
			return downloadMeta{}, ctx.Err()
		case <-t.C:
			p := resp.Progress() * 100
			bps := resp.BytesPerSecond()
			_, _ = fmt.Fprintf(os.Stderr, "download %.1f%% (%.1f KB/s) %s\n", p, bps/1024, filepath.Base(destPath))
		case <-resp.Done:
			if err := resp.Err(); err != nil {
				return downloadMeta{}, err
			}
			sha, err := sha256File(resp.Filename)
			if err != nil {
				return downloadMeta{}, err
			}
			ct := ""
			if resp.HTTPResponse != nil {
				ct = resp.HTTPResponse.Header.Get("Content-Type")
			}
			cl := resp.Size()
			if cl <= 0 {
				if fi, statErr := os.Stat(resp.Filename); statErr == nil {
					cl = fi.Size()
				}
			}
			status := 200
			if resp.HTTPResponse != nil && resp.HTTPResponse.StatusCode != 0 {
				status = resp.HTTPResponse.StatusCode
			}
			return downloadMeta{StatusCode: status, ContentType: ct, ContentLength: cl, SHA256: sha}, nil
		}
	}
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func extractFirstLinesFromZip(zipPath string, target *regexp.Regexp, maxLines int) (string, []string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = zr.Close() }()

	var chosen *zip.File
	for i := range zr.File {
		f := zr.File[i]
		name := filepath.ToSlash(f.Name)
		if f.FileInfo().IsDir() {
			continue
		}
		if target.MatchString(name) {
			chosen = f
			break
		}
	}
	if chosen == nil {
		for i := range zr.File {
			f := zr.File[i]
			if !f.FileInfo().IsDir() {
				chosen = f
				break
			}
		}
	}
	if chosen == nil {
		return "", nil, errors.New("zip has no files")
	}

	rc, err := chosen.Open()
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = rc.Close() }()

	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 1024), 10*1024*1024)

	lines := make([]string, 0, maxLines)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) >= maxLines {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", nil, err
	}
	if len(lines) == 0 {
		return "", nil, errors.New("selected file produced 0 lines")
	}
	return chosen.Name, lines, nil
}

func findRepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	wd, _ = filepath.Abs(wd)
	for {
		if _, err := os.Stat(filepath.Join(wd, "go.mod")); err == nil {
			return wd, nil
		}
		parent := filepath.Dir(wd)
		if parent == wd {
			return "", errors.New("repo root not found (go.mod)")
		}
		wd = parent
	}
}

func sanitizeFileName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "_")
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, "\\", "_")
	keep := func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r
		case r >= 'A' && r <= 'Z':
			return r
		case r >= '0' && r <= '9':
			return r
		case r == '_' || r == '-' || r == '.':
			return r
		default:
			return '_'
		}
	}
	return strings.Map(keep, s)
}

func exitErr(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func exitf(format string, args ...any) {
	exitErr(fmt.Errorf(format, args...))
}
