package opencode

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
)

// nativeCallPattern admits bounded upstream call identifiers without granting authority from them.
// nativeCallPattern принимает ограниченные upstream call IDs без выдачи ими полномочий.
var nativeCallPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,255}$`)

// RemoveManagedHome removes a joined native process's private HOME, including its read-only config.
// Callers must separately prove process termination; this function grants no cleanup authority.
// RemoveManagedHome удаляет private HOME завершённого native process, включая read-only config.
// Caller отдельно доказывает process termination; функция не выдаёт cleanup authority.
func RemoveManagedHome(home string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return ErrProtocol
	}
	defer root.Close()
	return os.RemoveAll(home)
}

// VerifyManagedToolIdentity removes the hook-only envelope after checking its exact execution and arguments.
// The opaque identity is suitable for receipt deduplication, never for authorization or a grant.
// VerifyManagedToolIdentity удаляет hook-only envelope после проверки exact execution и arguments.
// Opaque identity пригодна для receipt deduplication, но не authorization либо grant.
func VerifyManagedToolIdentity(raw json.RawMessage, server, revision, key string) (json.RawMessage, string, error) {
	var params struct {
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
		Metadata  json.RawMessage            `json:"_meta,omitempty"`
	}
	if len(raw) > 2<<20 || (server != "kodex" && server != "workspace") || len(key) != 64 || len(revision) != 64 || internalrpcauth.DecodeStrictJSON(raw, &params) != nil {
		return nil, "", ErrProtocol
	}
	var metadata struct {
		ProgressToken   json.RawMessage `json:"progressToken"`
		NativeSessionID json.RawMessage `json:"ai.opencode/sessionID,omitempty"`
	}
	if len(params.Metadata) > 0 {
		if internalrpcauth.DecodeStrictJSON(params.Metadata, &metadata) != nil || len(metadata.ProgressToken) == 0 || len(metadata.ProgressToken) > 256 || bytes.Equal(metadata.ProgressToken, []byte("null")) {
			return nil, "", ErrProtocol
		}
		var token any
		if json.Unmarshal(metadata.ProgressToken, &token) != nil {
			return nil, "", ErrProtocol
		}
		switch token.(type) {
		case string, float64:
		default:
			return nil, "", ErrProtocol
		}
	}
	var proof struct {
		Payload string `json:"payload"`
		MAC     string `json:"mac"`
	}
	if internalrpcauth.DecodeStrictJSON(params.Arguments["__kodex_native"], &proof) != nil || len(proof.Payload) > 1<<20 {
		return nil, "", ErrProtocol
	}
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(proof.Payload))
	provided, err := hex.DecodeString(proof.MAC)
	if err != nil || !hmac.Equal(provided, mac.Sum(nil)) {
		return nil, "", ErrProtocol
	}
	var payload struct {
		SessionID string                     `json:"session_id"`
		CallID    string                     `json:"call_id"`
		Tool      string                     `json:"tool"`
		Revision  string                     `json:"revision"`
		Input     map[string]json.RawMessage `json:"input"`
	}
	if internalrpcauth.DecodeStrictJSON([]byte(proof.Payload), &payload) != nil || !nativeSessionPattern.MatchString(payload.SessionID) || !nativeCallPattern.MatchString(payload.CallID) || payload.Tool != server+"_"+params.Name || payload.Revision != revision || payload.Input == nil {
		return nil, "", ErrProtocol
	}
	if len(metadata.NativeSessionID) != 0 {
		var sessionID string
		if json.Unmarshal(metadata.NativeSessionID, &sessionID) != nil || sessionID != payload.SessionID {
			return nil, "", ErrProtocol
		}
		// Native location metadata is used only for the local match against the signed session.
		// Native metadata используется лишь для локальной сверки с подписанной сессией.
		metadata.NativeSessionID = nil
		params.Metadata, _ = json.Marshal(metadata)
	}
	delete(params.Arguments, "__kodex_native")
	// Both objects are encoded by the same codec; map order and string escapes carry no authority.
	// Оба object кодируются одинаково: порядок map и string escapes не несут authority.
	actual, _ := json.Marshal(params.Arguments)
	expected, _ := json.Marshal(payload.Input)
	if !bytes.Equal(actual, expected) {
		return nil, "", ErrProtocol
	}
	clean, err := json.Marshal(params)
	if err != nil || len(clean) > 1<<20 {
		return nil, "", ErrProtocol
	}
	id := sha256.Sum256([]byte(payload.SessionID + "\x00" + payload.CallID))
	return clean, "ncall_" + hex.EncodeToString(id[:]), nil
}
