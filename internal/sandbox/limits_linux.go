package sandbox

import "syscall"

// limitSelf caps what this process and its children may use. The limits are
// hard, so code that takes over the process cannot raise them.
func limitSelf() error {
	for resource, limit := range map[int]uint64{
		syscall.RLIMIT_AS:     8 << 30, // Address space; the Go runtime reserves far more than it uses.
		syscall.RLIMIT_CPU:    900,     // Seconds, across all files of one session.
		syscall.RLIMIT_FSIZE:  0,       // Analyzers never write files.
		syscall.RLIMIT_CORE:   0,
		syscall.RLIMIT_NOFILE: 256,
	} {
		if err := syscall.Setrlimit(resource, &syscall.Rlimit{Cur: limit, Max: limit}); err != nil {
			return err
		}
	}
	return nil
}
