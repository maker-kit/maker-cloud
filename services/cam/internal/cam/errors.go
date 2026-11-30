package cam

import "errors"

var (
	ErrUnauthenticated     = errors.New("cam: unauthenticated")
	ErrInvalidArgument     = errors.New("cam: invalid argument")
	ErrArchiveTooLarge     = errors.New("cam: archive exceeds size limit")
	ErrObjectNotFound      = errors.New("cam: controlled archive not found")
	ErrArchiveMismatch     = errors.New("cam: archive metadata mismatch")
	ErrIdempotencyConflict = errors.New("cam: idempotency key conflict")
	ErrJobNotFound         = errors.New("cam: job not found")
	ErrJobNotCancellable   = errors.New("cam: job is not cancellable")
	ErrArtifactNotFound    = errors.New("cam: artifact not found")
	ErrWorkerFailed        = errors.New("cam: worker failed")
	ErrWorkerContract      = errors.New("cam: worker contract violation")
)
