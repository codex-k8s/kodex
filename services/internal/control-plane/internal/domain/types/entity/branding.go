package entity

// Branding is the current organization's display configuration. CanEdit is an actor-specific UI hint.
// Branding содержит текущее оформление организации. CanEdit подсказывает интерфейсу доступность редактирования для субъекта.
type Branding struct {
	DisplayName string
	LogoPNG     []byte
	Version     int64
	CanEdit     bool
}
