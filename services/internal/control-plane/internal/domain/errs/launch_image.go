package errs

import "errors"

// LaunchImageReview identifies a build that needs an explicit owner action before use.
// LaunchImageReview обозначает сборку, требующую явного действия ответственного.
const LaunchImageReview = "ROLE_IMAGE_REVIEW_REQUIRED"

// ErrLaunchImageReview prevents automatic repetition of terminal builds and promotion.
// ErrLaunchImageReview исключает автоматический повтор завершённой сборки и публикации.
var ErrLaunchImageReview = errors.Join(ErrConflict, errors.New("role image requires review"))
