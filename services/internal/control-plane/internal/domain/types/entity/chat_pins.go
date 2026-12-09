package entity

// ChatPinIdentity stores only a canonical navigation locator. Its fields do not authorize
// access to the project, employee, workflow, work or session.
// ChatPinIdentity хранит только локатор навигации. Поля не выдают доступ к ресурсу.
type ChatPinIdentity struct {
	Kind       string `json:"kind"`
	Ref        string `json:"ref"`
	ProjectRef string `json:"projectRef,omitempty"`
	WorkRef    string `json:"workRef,omitempty"`
}

// ChatPin describes a currently accessible locator with server-derived presentation data.
// ChatPin описывает доступный локатор с определёнными сервером названиями.
type ChatPin struct {
	ChatPinIdentity
	Title, ProjectName string
}

// ChatPinPage is the ordered personal collection at a version used for concurrent replacement.
// ChatPinPage — упорядоченная персональная коллекция с версией для конкурентного обновления.
type ChatPinPage struct {
	Items   []ChatPin
	Version int64
}
