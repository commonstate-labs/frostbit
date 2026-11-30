//go:build linux

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dex/utils"

	"golang.org/x/sys/unix"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dex-fd-launch:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: dex-fd-launch serve [flags] -- [target-args...] | push [flags]")
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:])
	case "push":
		return runPush(args[1:])
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func splitDoubleDash(args []string) ([]string, []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func parseAllowedUIDs(spec string) (map[uint32]struct{}, error) {
	out := map[uint32]struct{}{}
	if strings.TrimSpace(spec) == "" {
		out[uint32(os.Geteuid())] = struct{}{}
		return out, nil
	}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid --allow-uid %q: %w", part, err)
		}
		out[uint32(v)] = struct{}{}
	}
	if len(out) == 0 {
		return nil, errors.New("empty --allow-uid list")
	}
	return out, nil
}

func runServe(args []string) error {
	flagArgs, targetArgs := splitDoubleDash(args)
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	sockPath := fs.String("socket", "/run/dex-node/launch.sock", "one-shot UNIX domain socket path")
	timeout := fs.Duration("timeout", 60*time.Second, "maximum wait for secret push")
	allowUID := fs.String("allow-uid", "", "comma-separated peer UIDs permitted via SO_PEERCRED (default: current euid)")
	targetBin := fs.String("target-bin", "", "absolute path to dex-node or frost-guardian executable")
	mode := fs.String("mode", "node", "launch mode: node or guardian")
	genesisSharesDir := fs.String("genesis-shares-dir", "", "optional sealed FROST genesis shares dir (enabled only when push sets --import-genesis)")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if *mode != "node" && *mode != "guardian" {
		return fmt.Errorf("invalid --mode %q (want node or guardian)", *mode)
	}
	if *timeout < time.Second || *timeout > 5*time.Minute {
		return errors.New("--timeout must be between 1s and 5m")
	}
	if !filepath.IsAbs(*targetBin) {
		return errors.New("--target-bin must be an absolute path")
	}
	info, err := os.Stat(*targetBin)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return fmt.Errorf("--target-bin %s is not an executable file", *targetBin)
	}
	allowedUIDs, err := parseAllowedUIDs(*allowUID)
	if err != nil {
		return err
	}
	if err := utils.HardenSecretMemory(); err != nil {
		return fmt.Errorf("harden process memory: %w", err)
	}
	if err := removeStaleSocket(*sockPath); err != nil {
		return err
	}
	prevUmask := unix.Umask(0077)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: *sockPath, Net: "unix"})
	unix.Umask(prevUmask)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *sockPath, err)
	}
	socketClosed := false
	cleanupSocket := func() {
		if !socketClosed {
			socketClosed = true
			_ = ln.Close()
			_ = os.Remove(*sockPath)
		}
	}
	defer cleanupSocket()
	if err := os.Chmod(*sockPath, 0600); err != nil {
		return fmt.Errorf("chmod %s: %w", *sockPath, err)
	}
	deadline := time.Now().Add(*timeout)
	if err := ln.SetDeadline(deadline); err != nil {
		return err
	}

	var frame launchFrame
	var activeConn *net.UnixConn
	for attempts := 0; attempts < 8; attempts++ {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return fmt.Errorf("awaiting secret push on %s: %w", *sockPath, err)
		}
		uid, err := peerUID(conn)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("read SO_PEERCRED: %w", err)
		}
		if _, ok := allowedUIDs[uid]; !ok {
			fmt.Fprintf(os.Stderr, "dex-fd-launch: rejected unauthorized peer uid=%d\n", uid)
			_, _ = conn.Write([]byte{ackErr})
			_ = conn.Close()
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		limit := int64(maxNodeFrame)
		if *mode == "guardian" {
			limit = maxGuardianFrame
		}
		raw, err := io.ReadAll(io.LimitReader(conn, limit+1))
		if err != nil || int64(len(raw)) > limit {
			clear(raw)
			_, _ = conn.Write([]byte{ackErr})
			_ = conn.Close()
			return errors.New("invalid or oversized launch frame")
		}
		parsed, err := decodeLaunchFrame(raw)
		clear(raw)
		if err != nil {
			_, _ = conn.Write([]byte{ackErr})
			_ = conn.Close()
			return err
		}
		if (*mode == "guardian") != (parsed.Flags&flagGuardianKeys != 0) {
			parsed.wipe()
			_, _ = conn.Write([]byte{ackErr})
			_ = conn.Close()
			return errors.New("launch frame mode mismatch")
		}
		frame = parsed
		activeConn = conn
		break
	}
	if activeConn == nil {
		return errors.New("too many unauthorized peer attempts")
	}
	defer frame.wipe()

	                                                                   
	cleanupSocket()

	finalArgs := make([]string, 0, len(targetArgs)+6)
	finalArgs = append(finalArgs, *targetBin)
	finalArgs = append(finalArgs, targetArgs...)

	fd3, err := writeSecretPipe(frame.Primary)
	if err != nil {
		_, _ = activeConn.Write([]byte{ackErr})
		_ = activeConn.Close()
		return err
	}
	fd4 := -1
	if frame.Flags&flagHasWrapKey != 0 {
		fd4, err = writeSecretPipe(frame.WrapKey)
		if err != nil {
			_ = unix.Close(fd3)
			_, _ = activeConn.Write([]byte{ackErr})
			_ = activeConn.Close()
			return err
		}
	}
	if *mode == "guardian" {
		finalArgs = append(finalArgs, "--keys-fd=3")
	} else {
		finalArgs = append(finalArgs, "--private-key-fd=3")
		if fd4 >= 0 {
			finalArgs = append(finalArgs, "--frost-wrap-key-fd=4")
		}
		if frame.Flags&flagImportGenesis != 0 {
			if strings.TrimSpace(*genesisSharesDir) == "" {
				_ = unix.Close(fd3)
				if fd4 >= 0 {
					_ = unix.Close(fd4)
				}
				_, _ = activeConn.Write([]byte{ackErr})
				_ = activeConn.Close()
				return errors.New("push requested --import-genesis but --genesis-shares-dir is unset")
			}
			if st, err := os.Stat(*genesisSharesDir); err != nil || !st.IsDir() {
				_ = unix.Close(fd3)
				if fd4 >= 0 {
					_ = unix.Close(fd4)
				}
				_, _ = activeConn.Write([]byte{ackErr})
				_ = activeConn.Close()
				return fmt.Errorf("--genesis-shares-dir %s does not exist", *genesisSharesDir)
			}
			finalArgs = append(finalArgs, "--frost-genesis-shares-dir="+*genesisSharesDir)
		}
	}

	frame.wipe()
	_, _ = activeConn.Write([]byte{ackOK})
	_ = activeConn.Close()

	                                                                                        
	if err := bindInheritedFD(fd3, 3); err != nil {
		return err
	}
	if fd4 >= 0 {
		if err := bindInheritedFD(fd4, 4); err != nil {
			return err
		}
	}
	return syscall.Exec(*targetBin, finalArgs, os.Environ())
}

func runPush(args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	sockPath := fs.String("socket", "/run/dex-node/launch.sock", "target one-shot UNIX socket path")
	mode := fs.String("mode", "node", "push mode: node or guardian")
	importGenesis := fs.Bool("import-genesis", false, "enable --frost-genesis-shares-dir on first boot")
	hasWrapKey := fs.Bool("has-wrap-key", false, "read line 2 on stdin as 32-byte hex FROST wrap key")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *mode != "node" && *mode != "guardian" {
		return fmt.Errorf("invalid --mode %q", *mode)
	}
	if err := utils.HardenSecretMemory(); err != nil {
		return fmt.Errorf("harden process memory: %w", err)
	}
	frame, err := readPushStdin(os.Stdin, *mode == "guardian", *importGenesis, *hasWrapKey)
	if err != nil {
		return err
	}
	defer frame.wipe()
	wire, err := encodeLaunchFrame(frame)
	frame.wipe()
	if err != nil {
		return err
	}
	defer clear(wire)
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: *sockPath, Net: "unix"})
	if err != nil {
		return fmt.Errorf("connect %s: %w", *sockPath, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(wire); err != nil {
		return fmt.Errorf("send frame: %w", err)
	}
	clear(wire)
	if err := conn.CloseWrite(); err != nil {
		return fmt.Errorf("close write: %w", err)
	}
	var ack [1]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil {
		return fmt.Errorf("read ack: %w", err)
	}
	if ack[0] != ackOK {
		return errors.New("launcher rejected secret frame")
	}
	return nil
}

func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("refusing to overwrite non-socket path %s", path)
	}
	return os.Remove(path)
}

func peerUID(conn *net.UnixConn) (uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e != nil {
			sockErr = e
			return
		}
		uid = cred.Uid
	}); err != nil {
		return 0, err
	}
	return uid, sockErr
}

func writeSecretPipe(secret []byte) (int, error) {
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		return -1, fmt.Errorf("pipe2: %w", err)
	}
	n, err := unix.Write(p[1], secret)
	_ = unix.Close(p[1])
	if err != nil || n != len(secret) {
		_ = unix.Close(p[0])
		return -1, fmt.Errorf("write secret pipe: %w", err)
	}
	return p[0], nil
}

func bindInheritedFD(src, dst int) error {
	if src == dst {
		_, err := unix.FcntlInt(uintptr(dst), unix.F_SETFD, 0)
		return err
	}
	if err := unix.Dup3(src, dst, 0); err != nil {
		return fmt.Errorf("dup3(%d->%d): %w", src, dst, err)
	}
	return unix.Close(src)
}
