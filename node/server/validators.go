package server

import (
	"context"
	"encoding/json"
	"net/http"

	"teon.network/validatorpolicy"
)

func (s *Server) HandleValidators(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	policy := s.Blockchain.GetValidatorPolicy()
	if policy == nil {
		http.Error(w, "validator admission is not configured", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{Success: true, Data: map[string]any{"policy": policy, "height": s.Blockchain.GetLatestIndex(), "admission_mode": "quorum"}})
}

func (s *Server) HandleValidatorAdmission(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	client, ok := s.ConsensusClient.(interface {
		SubmitValidatorAdmission(context.Context, *validatorpolicy.Admission) (string, error)
	})
	if !ok {
		http.Error(w, "validator admission is not configured", http.StatusServiceUnavailable)
		return
	}
	var admission validatorpolicy.Admission
	if err := s.decodeJSON(w, r, &admission); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	candidate := s.Blockchain.CloneCommitted()
	if err := candidate.ApplyValidatorAdmission(admission, candidate.GetLatestIndex()+1); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	hash, err := client.SubmitValidatorAdmission(r.Context(), &admission)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(Response{Success: true, Data: map[string]any{"consensus_hash": hash, "status": "submitted"}})
}
