package codex

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// invalidModelMeasurementMessage keeps malformed private payload diagnostics fixed and secret-free.
// invalidModelMeasurementMessage сохраняет фиксированную несекретную диагностику неверного private payload.
const invalidModelMeasurementMessage = "invalid model measurement"

// serveModelMeasurement accepts only the private provider bridge bearer and exact immutable revision, then forwards a bounded typed observation.
// It neither proxies arbitrary URLs nor accepts execution identity from the body; owner validation remains downstream.
// serveModelMeasurement принимает лишь bearer закрытого provider bridge и точную immutable revision, затем передаёт ограниченное typed измерение.
// Не проксирует произвольные URL и не принимает execution identity из body; owner validation остаётся downstream.
func serveModelMeasurement(writer http.ResponseWriter, request *http.Request, token, revision string, observe func(runtimecontract.RuntimeActivity) error) {
	if observe == nil || !validProviderObservationRequest(request, "/model-measurements", token, revision) {
		http.Error(writer, "invalid model measurement binding", http.StatusBadRequest)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, runtimecontract.MaximumModelMeasurementBytes)
	raw, err := io.ReadAll(request.Body)
	if err != nil {
		http.Error(writer, invalidModelMeasurementMessage, http.StatusBadRequest)
		return
	}
	measurement, err := runtimecontract.DecodeModelMeasurement(raw)
	if err != nil || measurement.Source != "HTTP_REQUEST" {
		http.Error(writer, invalidModelMeasurementMessage, http.StatusBadRequest)
		return
	}
	if observe(runtimecontract.RuntimeActivity{ModelMeasurement: &measurement}) != nil {
		http.Error(writer, "model measurement delivery failed", http.StatusServiceUnavailable)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

// validProviderObservationRequest authenticates the exact private path and execution revision.
// validProviderObservationRequest удостоверяет точный закрытый путь и редакцию исполнения.
func validProviderObservationRequest(request *http.Request, path, token, revision string) bool {
	return len(token) == 64 && len(revision) == 64 && request.Method == http.MethodPost && request.URL.Path == path &&
		request.URL.RawPath == "" && request.URL.RawQuery == "" && !request.URL.ForceQuery && request.Header.Get("Content-Type") == "application/json" &&
		subtle.ConstantTimeCompare([]byte(request.Header.Get("Authorization")), []byte("Bearer "+token)) == 1 && request.Header.Get("X-Kodex-Runtime-Revision") == revision
}

// serveModelInput accepts a single sanitized snapshot part on the same private provider bridge.
// serveModelInput принимает одну санитаризованную часть снимка через тот же закрытый provider bridge.
func serveModelInput(writer http.ResponseWriter, request *http.Request, token, revision string, observe func(runtimecontract.RuntimeActivity) error) {
	if observe == nil || !validProviderObservationRequest(request, "/model-inputs", token, revision) {
		http.Error(writer, "invalid model input binding", http.StatusBadRequest)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 2*runtimecontract.ModelInputSnapshotChunkBytes))
	decoder.DisallowUnknownFields()
	var part runtimecontract.ModelInputChunk
	if decoder.Decode(&part) != nil || part.Validate() != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(writer, "invalid model input snapshot", http.StatusBadRequest)
		return
	}
	if observe(runtimecontract.RuntimeActivity{ModelInput: &part}) != nil {
		http.Error(writer, "model input snapshot delivery failed", http.StatusServiceUnavailable)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}
