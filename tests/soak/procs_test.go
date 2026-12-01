//go:build soak

package soak

import (
	"encoding/csv"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// sidecarProcesses lists the running parser sidecar processes: their PIDs and resident memory in
// bytes. It shells out to tasklist (Windows) or ps (elsewhere), so the test needs no extra
// dependency.
func sidecarProcesses() (map[int]int64, error) {
	out := map[int]int64{}
	if runtime.GOOS == "windows" {
		b, err := exec.Command("tasklist", "/FO", "CSV", "/NH", "/FI", "IMAGENAME eq qryvanta-tsqlparser.exe").Output()
		if err != nil {
			return nil, err
		}
		recs, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
		if err != nil {
			return out, nil // "INFO: No tasks are running..." is not CSV
		}
		for _, r := range recs {
			if len(r) < 5 {
				continue
			}
			pid, err := strconv.Atoi(r[1])
			if err != nil {
				continue
			}
			kb, _ := strconv.ParseInt(strings.Map(func(c rune) rune {
				if c >= '0' && c <= '9' {
					return c
				}
				return -1
			}, r[4]), 10, 64)
			out[pid] = kb << 10
		}
		return out, nil
	}
	b, err := exec.Command("ps", "-eo", "pid=,rss=,args=").Output()
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.Contains(f[2], "qryvanta-tsqlparser") {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		kb, err2 := strconv.ParseInt(f[1], 10, 64)
		if err1 == nil && err2 == nil {
			out[pid] = kb << 10
		}
	}
	return out, nil
}

// killProcess ends a process abruptly, as a crash would.
func killProcess(pid int) error {
	if runtime.GOOS == "windows" {
		return exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid)).Run()
	}
	return exec.Command("kill", "-9", strconv.Itoa(pid)).Run()
}
