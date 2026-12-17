package web

import "net/http"

func (s *Server) statistics(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "week"
	}
	report, err := s.svc.Statistics(r.Context(), u.ID, id, period)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
