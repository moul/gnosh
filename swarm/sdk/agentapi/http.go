package agentapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/gnosh-ai/gnosh/swarm/sdk"
)

func Register(mux *http.ServeMux, b Backend) {
	mux.HandleFunc("GET /v1/missions/{mission}/objectives/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !validHeader(r.Header.Get("Swarm-Actor")) {
			respond(w, nil, invalid("missing or invalid Swarm-Actor"))
			return
		}
		objective, problem := b.ReadGoal(r.PathValue("mission"), r.PathValue("id"))
		respond(w, objective, problem)
	})
	register(mux, b, "actions", func(in sdk.ProposeActionInput) sdk.WriteOptions { return in.WriteOptions }, (*State).propose)
	register(mux, b, "observations", func(in sdk.RecordObservationInput) sdk.WriteOptions { return in.WriteOptions }, (*State).observe)
	register(mux, b, "evidence", func(in sdk.AttachEvidenceInput) sdk.WriteOptions { return in.WriteOptions }, (*State).verify)
	register(mux, b, "evaluations", func(in sdk.RequestEvaluationInput) sdk.WriteOptions { return in.WriteOptions }, (*State).evaluate)
}
func validHeader(s string) bool {
	if len(s) < 1 || len(s) > 160 {
		return false
	}
	for _, c := range s {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}
func register[I any](mux *http.ServeMux, b Backend, op string, opts func(I) sdk.WriteOptions, apply func(*State, I, string) (sdk.Receipt, *sdk.APIError)) {
	mux.HandleFunc("POST /v1/missions/{mission}/"+op, func(w http.ResponseWriter, r *http.Request) {
		if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
			respond(w, nil, &sdk.APIError{Status: 415, Code: "unsupported_media_type", Message: "expected application/json"})
			return
		}
		var in I
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil {
			respond(w, nil, invalid(err.Error()))
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			respond(w, nil, invalid("expected one object"))
			return
		}
		meta, actor := opts(in), r.Header.Get("Swarm-Actor")
		if !validHeader(meta.RequestID) || meta.RequestID != r.Header.Get("Idempotency-Key") || !validHeader(actor) {
			respond(w, nil, invalid("request_id must match Idempotency-Key, and Swarm-Actor is required"))
			return
		}
		match := ""
		if meta.IfRevision != nil {
			match = strconv.Quote(strconv.FormatUint(*meta.IfRevision, 10))
		}
		if match != r.Header.Get("If-Match") {
			respond(w, nil, invalid("if_revision must match If-Match"))
			return
		}
		receipt, problem := b.Transact(r.PathValue("mission"), command(op, actor, meta, in, apply))
		respond(w, receipt, problem)
	})
}
func respond(w http.ResponseWriter, v any, problem *sdk.APIError) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if problem != nil {
		w.WriteHeader(problem.Status)
		v = problem
	}
	_ = json.NewEncoder(w).Encode(v)
}
