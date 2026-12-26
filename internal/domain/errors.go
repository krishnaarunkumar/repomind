package domain

import "errors"

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
	// ErrBusy means the repository already has a queued or running job.
	ErrBusy = errors.New("an index job is already queued or running for this repository")
	// ErrLeaseLost means another worker has taken over the job.
	ErrLeaseLost = errors.New("the job is no longer assigned to this worker")
)
