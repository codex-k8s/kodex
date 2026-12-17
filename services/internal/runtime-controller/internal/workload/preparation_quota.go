package workload

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// temporaryPreparationQuota accepts the exact core Pod admission status only when the reported
// request fits each hard limit on its own. It never logs or forwards a namespace quota message.
// temporaryPreparationQuota принимает только отказ при создании точного Pod, если сам запрос
// укладывается в каждый указанный предел. Текст отказа не передаётся наружу и не попадает в журнал.
func temporaryPreparationQuota(err error, podName string) bool {
	var response apierrors.APIStatus
	if !errors.As(err, &response) {
		return false
	}
	status := response.Status()
	details := status.Details
	if status.Code != http.StatusForbidden || status.Reason != metav1.StatusReasonForbidden || status.Status != metav1.StatusFailure ||
		details == nil || details.Name != podName || details.Kind != "pods" || details.Group != "" || len(status.Message) > 4096 {
		return false
	}
	prefix := "pods " + strconv.Quote(podName) + " is forbidden: exceeded quota: "
	raw, ok := strings.CutPrefix(status.Message, prefix)
	if !ok {
		return false
	}
	name, raw, ok := strings.Cut(raw, ", requested: ")
	if !ok || !validDNSSubdomain(name) {
		return false
	}
	demand, raw, ok := strings.Cut(raw, ", used: ")
	if !ok {
		return false
	}
	consumption, hard, ok := strings.Cut(raw, ", limited: ")
	if !ok {
		return false
	}
	requested, used, limits := preparationQuotaValues(demand), preparationQuotaValues(consumption), preparationQuotaValues(hard)
	if len(requested) == 0 || len(requested) != len(used) || len(requested) != len(limits) {
		return false
	}
	for key, request := range requested {
		current, present := used[key]
		limit, bounded := limits[key]
		if !present || !bounded || request.Sign() <= 0 || request.Cmp(limit) > 0 {
			return false
		}
		current.Add(request)
		if current.Cmp(limit) <= 0 {
			return false
		}
	}
	return true
}

// quotaQuantityShape bounds canonical Pod quantities before arithmetic and rejects unbounded exponents.
// quotaQuantityShape ограничивает канонические значения ресурсов Pod до вычислений и исключает неограниченные экспоненты.
var quotaQuantityShape = regexp.MustCompile(`^[0-9]{1,19}([numkMGTPE]|[KMGTPE]i)?$`)

// preparationQuotaValues decodes a bounded set of nonnegative core Pod resources in Kubernetes
// quantity notation. Unknown keys, duplicates and incomplete pairs invalidate the entire observation.
// preparationQuotaValues разбирает ограниченный набор неотрицательных ресурсов Pod в единицах
// Kubernetes. Неизвестный ключ, дубликат или неполная пара исключают всё наблюдение.
func preparationQuotaValues(raw string) map[string]resource.Quantity {
	values := make(map[string]resource.Quantity)
	for pair := range strings.SplitSeq(raw, ",") {
		key, value, ok := strings.Cut(pair, "=")
		if _, duplicate := values[key]; !ok || duplicate || !quotaQuantityShape.MatchString(value) {
			return nil
		}
		switch key {
		case "pods", "count/pods", "cpu", "memory", "ephemeral-storage",
			"requests.cpu", "requests.memory", "requests.ephemeral-storage",
			"limits.cpu", "limits.memory", "limits.ephemeral-storage":
		default:
			return nil
		}
		quantity, err := resource.ParseQuantity(value)
		if err != nil || quantity.Sign() < 0 {
			return nil
		}
		values[key] = quantity
	}
	return values
}
