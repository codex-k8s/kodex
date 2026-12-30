package credentialmaterializer

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// VerifyAutomation verifies one exact key in the configured Secret. Rotating unrelated entries
// may advance the object version but never changes the required UID and content digest.
// VerifyAutomation сверяет один точный ключ в заданном Secret. Изменение других записей меняет
// версию объекта, но не отменяет проверку UID и хеша содержимого.
func (k *Kubernetes) VerifyAutomation(ctx context.Context, rev entity.IntegrationCredentialRevision, message, signature []byte) (bool, error) {
	key := rev.Ref
	if !validDataKey(key) || !strings.HasPrefix(key, "integration-") || rev.SecretRef != k.namespace+"/"+k.secretName+"#"+key || rev.Revision < 1 || rev.SecretResourceVersion == "" || rev.SecretUID == "" {
		return false, nil
	}
	secret, err := k.client.CoreV1().Secrets(k.namespace).Get(ctx, k.secretName, metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	raw := secret.Data[key]
	defer clear(raw)
	sum := sha256.Sum256(raw)
	if string(secret.UID) != rev.SecretUID || len(raw) < 32 || hex.EncodeToString(sum[:]) != rev.ContentSHA256 {
		return false, nil
	}
	mac := hmac.New(sha256.New, raw)
	mac.Write(message)
	return hmac.Equal(signature, mac.Sum(nil)), nil
}
