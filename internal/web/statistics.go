package web

import (
	"net/http"
	"strconv"
)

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
	report, err := s.svc.StatisticsOverview(r.Context(), u.ID, id, period)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) memberStatistics(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	days := 7
	if r.URL.Query().Has("days") {
		days, err = strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil {
			writeErr(w, coreBad("天数无效"))
			return
		}
	}
	report, err := s.svc.MemberStatistics(r.Context(), u.ID, id, days)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
