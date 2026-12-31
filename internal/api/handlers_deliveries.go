package api

import (
	"net/http"
	"strings"

	"private-gateway/internal/core"
)

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	page, err := s.svc.ListDeliveries(r.Context(), core.DeliveryFilter{
		Tab:    strings.TrimSpace(q.Get("tab")),
		Query:  q.Get("q"),
		Limit:  queryInt(r, "limit", 25, 1, 100),
		Offset: queryInt(r, "offset", 0, 0, 1000000),
	})
	if err != nil {
		s.fail(w, r, "deliveries.list", err)
		return
	}
	if page.Items == nil {
		page.Items = []core.DeliveryItem{}
	}
	if page.Counts == nil {
		page.Counts = map[string]int{}
	}
	s.writeJSON(w, http.StatusOK, page)
}
