package runtimecontract

import "testing"

// TestEmployeeResultLimits checks optional ceilings without charging runner records.
// TestEmployeeResultLimits проверяет необязательные квоты без учёта служебных записей.
func TestEmployeeResultLimits(t *testing.T) {
	files := []RunnerArtifact{{FileName: "result.md"}, {FileName: "workspace-write-result.json"}, {FileName: "a.XLSX", Content: []byte("ab")}, {FileName: "b.pdf", Content: []byte("c")}}
	var none *RuntimeWorkspaceLimits
	good := RuntimeWorkspaceLimits{MaxBytes: 2048, MaxFiles: 10, ResultCount: 2, ResultTotalBytes: 3, ResultFileBytes: 2, ResultExtensions: "xlsx,pdf"}
	if none.ValidateResults(files) != nil || good.ValidateResults(files) != nil {
		t.Fatal("valid results rejected")
	}
	for _, bad := range []RuntimeWorkspaceLimits{{ResultCount: 1}, {ResultTotalBytes: 2}, {ResultFileBytes: 1}, {ResultExtensions: "xls,pdf"}, {ResultExtensions: "xlsx,pdf,"}, {ResultExtensions: "*"}} {
		bad.MaxBytes, bad.MaxFiles = 2048, 10
		if bad.ValidateResults(files) == nil {
			t.Fatal("accepted quota violation", bad)
		}
	}
}
