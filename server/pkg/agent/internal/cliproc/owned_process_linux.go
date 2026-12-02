package cliproc

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func waitLeader(pid int) error {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err != unix.EINTR {
			return err
		}
	}
}

// Keep a pidfd for every proven descendant until shutdown finishes. Its
// parent may disappear during TERM, and the numeric PID may subsequently recycle.
type ownedTargets map[int]int

func (known ownedTargets) close() {
	for _, fd := range known {
		_ = unix.Close(fd)
	}
}

func pidfdRunning(fd int) bool {
	p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	n, err := unix.Poll(p, 0)
	return err == nil && n == 0
}

type procRelation struct{ parent, session int }

func relation(pid int) (procRelation, bool) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	end := bytes.LastIndexByte(stat, ')')
	if err != nil || end < 0 {
		return procRelation{}, false
	}
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 4 || fields[0] == "Z" || fields[0] == "X" {
		return procRelation{}, false
	}
	parent, e := strconv.Atoi(fields[1])
	session, f := strconv.Atoi(fields[3])
	return procRelation{parent, session}, e == nil && f == nil
}

func (o *processOwner) carriesMarker(pid int) bool {
	env, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	return o.matchesEnvironment(env)
}

func (o *processOwner) signalOwned(sig syscall.Signal, known ownedTargets) bool {
	// NSpid is relative to the namespace in which this procfs was mounted.
	// pidfd_open interprets its argument in the caller's namespace.
	status, err := os.ReadFile("/proc/self/status")
	if err != nil || !sameProcNamespace(status, os.Getpid()) {
		o.warnInspection(errors.New("cannot verify procfs PID namespace"))
		return false
	}
	leader := o.leader()
	var candidates []int
	children := make(map[int][]int)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		o.warnInspection(err)
		return false
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || !eligible(pid) {
			continue
		}
		r, ok := relation(pid)
		if !ok {
			continue
		}
		if fd, ok := known[pid]; ok && pidfdRunning(fd) {
			candidates = append(candidates, pid)
		} else if r.session == leader || r.parent == leader || o.carriesMarker(pid) {
			candidates = append(candidates, pid)
		} else {
			children[r.parent] = append(children[r.parent], pid)
		}
	}
	groupFallback := false
	for i := 0; i < len(candidates); i++ {
		pid := candidates[i]
		if fd, ok := known[pid]; !ok || !pidfdRunning(fd) {
			if ok {
				_ = unix.Close(fd)
				delete(known, pid)
			}
			fd, err := unix.PidfdOpen(pid, 0)
			if err != nil {
				if err != unix.ESRCH {
					o.warnInspection(err)

				}
				// Older kernels can safely signal the still-anchored private group.
				if err == unix.ENOSYS && leader > 1 {
					if pgid, e := unix.Getpgid(pid); e == nil && pgid == leader {
						groupFallback = true
					}
				}
				continue
			}
			r, live := relation(pid)
			parentFD, hasParent := known[r.parent]
			if !live || !(r.session == leader || r.parent == leader || (hasParent && pidfdRunning(parentFD)) || o.carriesMarker(pid)) {
				_ = unix.Close(fd)
				continue
			}
			known[pid] = fd
		}
		candidates = append(candidates, children[pid]...)
	}
	found := groupFallback
	if groupFallback {
		_ = unix.Kill(-leader, sig)
	}
	for pid, fd := range known {
		if !pidfdRunning(fd) {
			_ = unix.Close(fd)
			delete(known, pid)
			continue
		}
		found = true
		if sig != 0 {
			if err := unix.PidfdSendSignal(fd, sig, nil, 0); err != nil && err != unix.ESRCH {
				o.warnInspection(err)
			}
		}
	}
	return found
}

func visitEnvironments(visit func([]byte)) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err == nil && eligible(pid) {
			env, _ := os.ReadFile("/proc/" + e.Name() + "/environ")
			visit(env)
		}
	}
}

func sameProcNamespace(status []byte, pid int) bool {
	for line := range strings.SplitSeq(string(status), "\n") {
		if ids, ok := strings.CutPrefix(line, "NSpid:"); ok {
			return strings.TrimSpace(ids) == strconv.Itoa(pid)
		}
	}
	return false
}
