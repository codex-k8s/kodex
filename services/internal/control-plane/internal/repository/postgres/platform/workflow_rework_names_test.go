package platform

import (
	"strings"
	"testing"
)

// TestWorkflowReworkLabelKeepsMarkdownInert checks that punctuation, direction overrides
// and long translated names cannot add links or new rows to the owner's plan.
// TestWorkflowReworkLabelKeepsMarkdownInert проверяет, что пунктуация, смена направления
// письма и длинные названия не добавляют ссылок или новых строк в план владельца.
func TestWorkflowReworkLabelKeepsMarkdownInert(t *testing.T) {
	value := workflowReworkLabel("  Имя\n\u202e`[Имя](https://example.test)\r\n# Заголовок ", 60)
	if value != "`Имя ’[Имя](https://example.test) # Заголовок`" {
		t.Fatal("workflow title escaped its inline code span")
	}
	if len([]rune(workflowReworkLabel(strings.Repeat("э", 655), 60))) != 62 {
		t.Fatal("workflow title exceeded the inline label budget")
	}
}
