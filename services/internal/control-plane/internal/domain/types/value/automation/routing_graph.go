package automation

import "errors"

// ErrChain identifies a cyclic, overly deep or unbound local automation route.
// ErrChain обозначает циклический, слишком глубокий или несвязанный локальный маршрут автоматизации.
var ErrChain = errors.New("invalid automation chain")

// MaxChainDepth limits the number of local triggers after the initiating run.
// MaxChainDepth ограничивает число переходов после начального запуска.
const MaxChainDepth = 8

// MaxDescendants limits fan-out under the lock of a trusted root, including parallel branches.
// MaxDescendants ограничивает число потомков под блокировкой доверенного корня с учётом параллельных веток.
const MaxDescendants = 64

// ValidateChain checks the proposed project graph with the replaced version removed.
// Only server-resolved target identities participate, regardless of filter values.
// ValidateChain проверяет граф проекта после исключения замещаемой версии.
// Учитываются только определённые сервером цели независимо от значений условий.
func ValidateChain(edges map[string][]string) error {
	depth := make(map[string]int, len(edges))
	var visit func(string, int) (int, error)
	visit = func(node string, level int) (int, error) {
		if node == "" || level > MaxChainDepth {
			return 0, ErrChain
		}
		if n, ok := depth[node]; ok {
			if n < 0 || level+n > MaxChainDepth {
				return 0, ErrChain
			}
			return n, nil
		}
		depth[node] = -1
		n := 0
		for _, next := range edges[node] {
			tail, err := visit(next, level+1)
			if err != nil {
				return 0, err
			}
			n = max(n, 1+tail)
		}
		depth[node] = n
		return n, nil
	}
	for node := range edges {
		if _, err := visit(node, 0); err != nil {
			return err
		}
	}
	return nil
}

// AdmitChild rejects repeated ancestry across revisions and requires a reserved slot under the same root transaction.
// AdmitChild исключает повторы предков между ревизиями и требует свободного места в той же транзакции корня.
func AdmitChild(ancestors []string, target string, allocated int) error {
	if target == "" || len(ancestors) == 0 || len(ancestors) > MaxChainDepth || allocated < len(ancestors)-1 || allocated >= MaxDescendants {
		return ErrChain
	}
	seen := map[string]bool{target: true}
	for _, ancestor := range ancestors {
		if ancestor == "" || seen[ancestor] {
			return ErrChain
		}
		seen[ancestor] = true
	}
	return nil
}
