package api

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// docsDir resolves the project documentation directory both from the repository
// (tests/dev) and from the container working directory.
func docsDir() string {
	candidates := []string{"docs", "../../docs", "/app/docs"}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "docs"), filepath.Join(wd, "..", "..", "docs"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func listDocs() []string {
	dir := docsDir()
	if dir == "" {
		return []string{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// docTitle reads the first level-1 markdown heading from a document and falls
// back to a readable filename stem when the file has no heading.
func docTitle(dir, name string) string {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err == nil {
		limit := len(data)
		if limit > 4096 {
			limit = 4096
		}
		for _, line := range strings.Split(string(data[:limit]), "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
			if strings.HasPrefix(line, "# ") {
				if title := strings.TrimSpace(strings.TrimPrefix(line, "# ")); title != "" {
					return title
				}
			}
		}
	}
	stem := strings.TrimSuffix(name, ".md")
	stem = strings.ReplaceAll(stem, "-", " ")
	if stem == "" {
		return name
	}
	return strings.ToUpper(stem[:1]) + stem[1:]
}

func (s *Server) handleListDocs(w http.ResponseWriter, r *http.Request, _ session) {
	names := listDocs()
	dir := docsDir()
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		item := map[string]any{"name": n, "title": docTitle(dir, n)}
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil {
			item["updated_at"] = st.ModTime().Unix()
		}
		out = append(out, item)
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"docs": out})
}

func (s *Server) handleGetDoc(w http.ResponseWriter, r *http.Request, _ session) {
	name := r.PathValue("name")
	if name == "" || name != filepath.Base(name) || !strings.HasSuffix(name, ".md") || strings.Contains(name, "..") {
		s.writeError(w, http.StatusBadRequest, "invalid doc name")
		return
	}
	dir := docsDir()
	if dir == "" {
		s.writeError(w, http.StatusNotFound, "documentation not available")
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		s.writeError(w, http.StatusNotFound, "document not found")
		return
	}
	if len(data) > 512*1024 {
		data = data[:512*1024]
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"name": name, "content": string(data)})
}
