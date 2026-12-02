package cliproc

import (
	"bytes"
	"encoding/binary"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Darwin idtype_t and libproc call numbers (bsd/sys/proc_info_private.h).
const (
	waitPID                     = 1
	procInfoPIDInfo             = 2
	procPIDUniqueIdentifierInfo = 17
	procInfoSignalAuditToken    = 0x11
	zombieState                 = 5
)

func waitLeader(pid int) error {
	var info [128]byte
	for {
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, waitPID, uintptr(pid), uintptr(unsafe.Pointer(&info)), unix.WEXITED|unix.WNOWAIT, 0, 0)
		if err == 0 {
			return nil
		}
		if err != syscall.EINTR {
			return err
		}
	}
}

func (o *processOwner) matches(pid int) bool {
	if sid, err := unix.Getsid(pid); err == nil && sid == o.cmd.Process.Pid {
		return true
	}
	args, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(args) < 4 {
		return false
	}
	argc := binary.NativeEndian.Uint32(args)
	_, args, ok := bytes.Cut(args[4:], []byte{0}) // executable path and alignment padding
	if !ok {
		return false
	}
	args = bytes.TrimLeft(args, "\x00")
	for range argc {
		_, args, ok = bytes.Cut(args, []byte{0})
		if !ok {
			return false
		}
	}
	return o.matchesEnvironment(args)
}

// proc_uniqidentifierinfo's parent unique ID survives reparenting to launchd.
// IDVersion binds a signal to the executable that was actually inspected.
type darwinProcessID struct {
	executable             [16]byte
	uniqueID, parentID     uint64
	version, parentVersion uint32
	reserved               [2]uint64
}

func readDarwinProcessID(pid int) (darwinProcessID, bool) {
	var id darwinProcessID
	n, _, err := syscall.Syscall6(syscall.SYS_PROC_INFO, procInfoPIDInfo, uintptr(pid), procPIDUniqueIdentifierInfo, 1, uintptr(unsafe.Pointer(&id)), unsafe.Sizeof(id))
	return id, err == 0 && n == unsafe.Sizeof(id) && id.uniqueID != 0
}

type ownedTargets map[uint64]bool

func (ownedTargets) close() {}

func (o *processOwner) signalOwned(keepLeader bool, sig syscall.Signal, known ownedTargets) bool {
	procs, _ := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Geteuid())
	type target struct {
		pid int
		id  darwinProcessID
	}
	var owned []target
	children := make(map[uint64][]target)
	if leader, ok := readDarwinProcessID(o.cmd.Process.Pid); ok {
		known[leader.uniqueID] = true
	}
	for _, proc := range procs {
		pid := int(proc.Proc.P_pid)
		if !o.eligible(pid, keepLeader) || proc.Proc.P_stat == zombieState {
			continue
		}
		id, ok := readDarwinProcessID(pid)
		if !ok {
			continue
		}
		t := target{pid, id}
		if !known[id.uniqueID] && !known[id.parentID] {
			if !o.matches(pid) {
				children[id.parentID] = append(children[id.parentID], t)
				continue
			}
			if current, ok := readDarwinProcessID(pid); !ok || current != id {
				continue
			}
		}
		owned = append(owned, t)
	}
	found := false
	for i := 0; i < len(owned); i++ {
		t := owned[i]
		known[t.id.uniqueID] = true
		owned = append(owned, children[t.id.uniqueID]...)
		if keepLeader {
			if !o.outsideTree(t.pid) {
				continue
			}
			// A short-lived child may have exited during the ancestry walk.
			current, ok := readDarwinProcessID(t.pid)
			if !ok || current.uniqueID != t.id.uniqueID {
				continue
			}
			proc, err := unix.SysctlKinfoProc("kern.proc.pid", t.pid)
			if err != nil || proc.Proc.P_stat == zombieState {
				continue
			}
		}
		found = true
		if sig == 0 {
			return true
		}
		token := [8]uint32{5: uint32(t.pid), 7: t.id.version}
		// libproc's proc_signal_with_audittoken rejects recycled PIDs.
		_, _, _ = syscall.Syscall6(syscall.SYS_PROC_INFO, procInfoSignalAuditToken, 0, uintptr(sig), 0, uintptr(unsafe.Pointer(&token)), unsafe.Sizeof(token))
	}
	return found
}

func processParent(pid int) int {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0
	}
	return int(proc.Eproc.Ppid)
}
