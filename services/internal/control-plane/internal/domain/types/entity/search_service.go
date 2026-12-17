package entity

// SearchServiceStatus exposes only the scale, readiness and deployment identity needed by the administrator.
// SearchServiceStatus показывает администратору только состояние реплик, готовность и отпечаток объекта.
type SearchServiceStatus struct {
	Service, State, Revision string
	Version                  int64
}

// SearchServiceChange pins a binary target to the identity returned by an authorized read.
// SearchServiceChange привязывает запуск или остановку к объекту, полученному при разрешённом чтении.
type SearchServiceChange struct {
	Service, Revision string
	Enabled           bool
}
