package query

// ModelInputFilter binds a diagnostic page or chunk to one exact run and request.
// ModelInputFilter связывает диагностическую страницу или часть с точным запуском и запросом.
type ModelInputFilter struct {
	RunRef, RequestRef string
	Offset, PartIndex  int32
	Formed             bool
}
