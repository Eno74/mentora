package extract

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

const (
	// workerMemory is how much address space the worker may add to what the
	// runtime had reserved at start. The largest accepted PDF and its text fit
	// many times over; a crafted allocation of gigabytes does not.
	workerMemory = 768 << 20
	// workerCPUSeconds stops a parser that spins.
	workerCPUSeconds = 30
)

// limitResources caps the worker's memory and CPU time. Past either cap the
// kernel or the runtime ends the process, and the parent reports the document
// as unreadable.
func limitResources() {
	if size, ok := addressSpace(); ok {
		limit := size + workerMemory
		_ = syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: limit, Max: limit})
	}
	_ = syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: workerCPUSeconds, Max: workerCPUSeconds})
}

// addressSpace is the process's current virtual size. The Go runtime reserves
// far more address space than it uses, so a ceiling has to sit above this.
func addressSpace() (uint64, bool) {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0, false
	}
	pages, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return pages * uint64(os.Getpagesize()), true
}
