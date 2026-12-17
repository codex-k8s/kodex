package errs

import "errors"

// LaunchImageBuilding identifies durable build work without accepting an execution.
// LaunchImageBuilding обозначает устойчивую постановку сборки без приёма запуска.
const LaunchImageBuilding = "ROLE_IMAGE_BUILD_PENDING"

// LaunchImageReview identifies a build that needs an explicit owner action before use.
// LaunchImageReview обозначает сборку, требующую явного действия ответственного.
const LaunchImageReview = "ROLE_IMAGE_REVIEW_REQUIRED"

// ErrLaunchImageBuilding closes a launch while preserving an authorized image build.
// ErrLaunchImageBuilding отклоняет запуск, сохраняя разрешённую сборку образа.
var ErrLaunchImageBuilding = errors.Join(ErrConflict, errors.New("role image build is pending"))

// ErrLaunchImageReview prevents automatic repetition of terminal builds and promotion.
// ErrLaunchImageReview исключает автоматический повтор завершённой сборки и публикации.
var ErrLaunchImageReview = errors.Join(ErrConflict, errors.New("role image requires review"))
