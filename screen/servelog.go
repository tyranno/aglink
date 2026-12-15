package main

import (
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// serveLog sends `serve` logging to ~/.aglink/aglink-screen-serve.log and
// records why the process ends. serve runs hidden from a scheduled task, so
// stderr is lost and a silent exit used to leave no trace. The returned func
// logs a panic (then re-raises it) and closes the file.
func serveLog() func() {
	var f *os.File
	if home, err := os.UserHomeDir(); err == nil {
		dir := filepath.Join(home, ".aglink")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			f, _ = os.OpenFile(filepath.Join(dir, "aglink-screen-serve.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		}
	}
	if f != nil {
		if st, err := f.Stat(); err == nil && st.Size() > 1<<20 {
			f.Truncate(0)
		}
		log.SetOutput(f)
	}
	log.Printf("serve: start pid=%d ppid=%d args=%v", os.Getpid(), os.Getppid(), os.Args[1:])

	// On Windows console close, logoff and shutdown arrive as SIGTERM/SIGINT.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		s := <-sig
		log.Printf("serve: signal %v, exiting", s)
		if f != nil {
			f.Sync()
		}
		os.Exit(0)
	}()

	return func() {
		if r := recover(); r != nil {
			log.Printf("serve: panic: %v", r)
			if f != nil {
				f.Sync()
			}
			panic(r)
		}
		if f != nil {
			f.Close()
		}
	}
}
