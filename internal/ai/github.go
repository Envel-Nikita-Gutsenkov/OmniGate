package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// githubAPIBase is a variable so tests can point at an httptest server.
var githubAPIBase = "https://api.github.com"

var (
	repoPartRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	wordRe     = regexp.MustCompile(`[\p{L}\p{N}_-]{3,}`)
)

// KnowledgeDoc is one documentation file fetched from a repository.
type KnowledgeDoc struct {
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Content string `json:"content"`
}

// BlobURL returns the GitHub web URL for a file path on the given branch.
func BlobURL(repo, branch, path string) string {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = "main"
	}
	return "https://github.com/" + repo + "/blob/" + url.PathEscape(branch) + "/" + strings.Join(urlPathEscapeSegments(path), "/")
}

// ValidateRepo validates an "owner/name" repository identifier.
func ValidateRepo(repo string) (string, error) {
	parts := strings.Split(strings.TrimSpace(repo), "/")
	if len(parts) != 2 || !repoPartRe.MatchString(parts[0]) || !repoPartRe.MatchString(parts[1]) {
		return "", errors.New("repository must be in owner/name format")
	}
	return parts[0] + "/" + parts[1], nil
}

// SyncRepo loads documentation files (Markdown/text) from a GitHub repository.
// A token is optional for public repositories; it is never logged or included
// in errors. The amount of downloaded data is bounded.
func SyncRepo(ctx context.Context, token, repo, branch string) ([]KnowledgeDoc, error) {
	repo, err := ValidateRepo(repo)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	token = strings.TrimSpace(token)
	branch = strings.TrimSpace(branch)
	doGet := func(endpoint, accept string, limit int64) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("User-Agent", "private-gateway-ai-assistant/1.0")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, sanitizeGithub(err, token)
		}
		defer resp.Body.Close()
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if rerr != nil {
			return nil, resp.StatusCode, sanitizeGithub(rerr, token)
		}
		if int64(len(data)) > limit {
			data = data[:limit]
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg := extractError(data)
			if resp.StatusCode == 404 {
				msg = "repository or path not found (check name and token access)"
			} else if resp.StatusCode == 401 {
				msg = "GitHub authentication failed (check token)"
			} else if resp.StatusCode == 403 {
				msg = "GitHub access forbidden or rate limited"
			}
			return nil, resp.StatusCode, sanitizeGithub(fmt.Errorf("GitHub API HTTP %d: %s", resp.StatusCode, msg), token)
		}
		return data, resp.StatusCode, nil
	}
	if branch == "" {
		meta, _, err := doGet(githubAPIBase+"/repos/"+repo, "application/vnd.github+json", 1<<20)
		if err != nil {
			return nil, err
		}
		var info struct {
			DefaultBranch string `json:"default_branch"`
		}
		_ = json.Unmarshal(meta, &info)
		branch = strings.TrimSpace(info.DefaultBranch)
		if branch == "" {
			branch = "main"
		}
	}
	treeURL := fmt.Sprintf("%s/repos/%s/git/trees/%s?recursive=1", githubAPIBase, repo, url.PathEscape(branch))
	treeData, _, err := doGet(treeURL, "application/vnd.github+json", 4<<20)
	if err != nil {
		return nil, err
	}
	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(treeData, &tree); err != nil {
		return nil, errors.New("invalid GitHub tree response")
	}
	type candidate struct {
		path string
		size int64
		rank int
		code bool
	}
	var cands []candidate
	for _, entry := range tree.Tree {
		if entry.Type != "blob" || entry.Size > 300*1024 {
			continue
		}
		lower := strings.ToLower(entry.Path)
		skip := false
		for _, banned := range []string{"node_modules/", "vendor/", ".git/", "dist/", "build/", "__pycache__/", ".venv/", "package-lock.json", "yarn.lock", "go.sum"} {
			if strings.Contains(lower, banned) {
				skip = true
				break
			}
		}
		if skip || strings.Contains(lower, ".min.") {
			continue
		}
		isDoc := strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") ||
			strings.HasSuffix(lower, ".rst") || strings.HasSuffix(lower, ".txt") ||
			strings.HasPrefix(strings.ToLower(baseName(entry.Path)), "readme")
		isCode := !isDoc && isCodeFile(lower)
		if !isDoc && !isCode {
			continue
		}
		rank := 50 + len(entry.Path)
		if strings.HasPrefix(lower, "docs/") || strings.HasPrefix(lower, "doc/") {
			rank = 10 + len(entry.Path)
		}
		if strings.HasPrefix(strings.ToLower(baseName(entry.Path)), "readme") {
			rank = len(entry.Path)
		}
		if isCode {
			rank = 500 + len(entry.Path)
			// Launcher UI files (JS/JSX/lang and the main HTML shells) are what the
			// support assistant needs to map real controls, so rank them above
			// generic code.
			if strings.HasPrefix(lower, "app/assets/js/ui/") || strings.HasPrefix(lower, "app/src/") ||
				strings.HasPrefix(lower, "app/assets/lang/") || entry.Path == "app/index.html" || entry.Path == "app/error.html" {
				rank = 200 + len(entry.Path)
			}
		}
		cands = append(cands, candidate{path: entry.Path, size: entry.Size, rank: rank, code: isCode})
	}
	if len(cands) == 0 {
		return nil, errors.New("no documentation files (.md/.txt/.rst) found in repository")
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].rank == cands[j].rank {
			return cands[i].path < cands[j].path
		}
		return cands[i].rank < cands[j].rank
	})
	var docCands, codeCands []candidate
	for _, c := range cands {
		if c.code {
			if len(codeCands) < 30 {
				codeCands = append(codeCands, c)
			}
		} else if len(docCands) < 40 {
			docCands = append(docCands, c)
		}
	}
	if len(docCands) == 0 && len(codeCands) == 0 {
		return nil, errors.New("no documentation files (.md/.txt/.rst) found in repository")
	}
	cands = append(docCands, codeCands...)
	var docs []KnowledgeDoc
	total, codeTotal := 0, 0
	for _, cand := range cands {
		if (cand.code && codeTotal >= 240*1024) || (!cand.code && total >= 400*1024) {
			continue
		}
		escapedPath := strings.Join(urlPathEscapeSegments(cand.path), "/")
		endpoint := fmt.Sprintf("%s/repos/%s/contents/%s?ref=%s", githubAPIBase, repo, escapedPath, url.QueryEscape(branch))
		limit := int64(128 * 1024)
		if cand.code {
			limit = 64 * 1024
		}
		data, _, err := doGet(endpoint, "application/vnd.github.raw", limit)
		if err != nil {
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" || containsBinary(content) {
			continue
		}
		maxChars := 12000
		if cand.code {
			if hasVeryLongLine(content, 2000) {
				continue
			}
			maxChars = 8000
		}
		if len(content) > maxChars {
			content = content[:maxChars] + "\n... (truncated)"
		}
		if cand.code {
			if codeTotal+len(content) > 240*1024 {
				continue
			}
			codeTotal += len(content)
		} else {
			if total+len(content) > 400*1024 {
				continue
			}
			total += len(content)
		}
		title := strings.TrimSuffix(baseName(cand.path), fileExt(baseName(cand.path)))
		if title == "" {
			title = cand.path
		}
		docs = append(docs, KnowledgeDoc{Repo: repo, Branch: branch, Path: cand.path, Title: title, URL: BlobURL(repo, branch, cand.path), Content: content})
	}
	if len(docs) == 0 {
		return nil, errors.New("no readable documentation files found in repository")
	}
	return docs, nil
}

func isCodeFile(lower string) bool {
	for _, ext := range []string{".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".java", ".kt", ".rb", ".rs", ".c", ".h", ".cc", ".cpp", ".hpp", ".cs", ".php", ".swift", ".sh", ".sql", ".lua", ".dart", ".vue", ".svelte", ".yml", ".yaml", ".toml", ".json", ".ini", ".conf", ".html", ".css"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func hasVeryLongLine(s string, max int) bool {
	for _, line := range strings.Split(s, "\n") {
		if len(line) > max {
			return true
		}
	}
	return false
}

func sanitizeGithub(err error, token string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "***")
	}
	if len(msg) > 400 {
		msg = msg[:400]
	}
	return errors.New(msg)
}

func urlPathEscapeSegments(p string) []string {
	parts := strings.Split(strings.ReplaceAll(p, "\\", "/"), "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		out = append(out, url.PathEscape(part))
	}
	return out
}

func fileExt(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		return name[i:]
	}
	return ""
}

func containsBinary(s string) bool {
	for _, r := range s {
		if r == 0 {
			return true
		}
	}
	return false
}

// SelectKnowledge picks the most relevant documents for a message using
// simple keyword overlap, bounded by maxDocs and maxChars.
func SelectKnowledge(docs []KnowledgeDoc, query string, maxDocs, maxChars int) []KnowledgeDoc {
	if len(docs) == 0 || maxDocs <= 0 || maxChars <= 0 {
		return nil
	}
	words := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(query), -1) {
		words[strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })] = true
	}
	type scored struct {
		doc   KnowledgeDoc
		score int
	}
	lowerQ := strings.ToLower(query)
	list := make([]scored, 0, len(docs))
	for _, d := range docs {
		lowerPath := strings.ToLower(d.Path)
		hay := strings.ToLower(d.Repo + " " + d.Path + " " + d.Title + " " + d.Content)
		score := 0
		for w := range words {
			if w == "" {
				continue
			}
			score += strings.Count(hay, w)
			// Path matches are a stronger signal than incidental body mentions,
			// so a question about a file surfaces that file over generic docs.
			if strings.Contains(lowerPath, w) {
				score += 4
			}
		}
		base := lowerPath
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		// Explicit filename mention (index.js, package.json, ...) wins outright.
		if strings.Contains(base, ".") && len(base) >= 4 && strings.Contains(lowerQ, base) {
			score += 12
		}
		if strings.Contains(lowerPath, "readme") {
			score++
		}
		list = append(list, scored{doc: d, score: score})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	out := make([]KnowledgeDoc, 0, maxDocs)
	total := 0
	for _, s := range list {
		if s.score <= 0 && len(out) > 0 {
			continue
		}
		if len(out) >= maxDocs || total >= maxChars {
			break
		}
		d := s.doc
		remain := maxChars - total
		if len(d.Content) > remain {
			if remain <= 100 {
				break
			}
			d.Content = d.Content[:remain]
		}
		total += len(d.Content)
		out = append(out, d)
	}
	return out
}
