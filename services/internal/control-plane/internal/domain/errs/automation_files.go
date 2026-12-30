package errs

import "errors"

// ErrAutomationFileRange signals an offset beyond an already authorized file, without disclosing its size.
// ErrAutomationFileRange указывает, что смещение вышло за границы разрешённого файла, без раскрытия его размера.
var ErrAutomationFileRange = errors.New("file offset out of range")
