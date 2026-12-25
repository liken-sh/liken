package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func serve(l net.Listener, h http.Handler) error {
	s := http.Server{Handler: h, ReadTimeout: 10 * time.Second, WriteTimeout: 16 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	fmt.Println("ready")
	return s.Serve(l)
}

func verify(paths []string) error {
	if len(paths) < 3 || len(paths) > 6 {
		return errors.New("check requires an account and two to five snapshots")
	}
	log, err := readAccount(paths[0])
	if err != nil {
		return err
	}
	var copies []snapshot
	for _, path := range paths[1:] {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, 32<<20))
		f.Close()
		if err != nil || len(data) >= 32<<20 {
			return fmt.Errorf("cannot read snapshot %q within 32 MiB", path)
		}
		var s snapshot
		if err = json.Unmarshal(data, &s); err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		copies = append(copies, s)
	}
	return check(os.Stdout, log, copies)
}

// show prints a file, because the image has no other program.
func show(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(b)
	return err
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "probe", "refused":
			if len(args) == 5 {
				return probe(args[1], args[2], args[3], args[4], args[0] == "refused")
			}
		case "show":
			if len(args) == 2 {
				return show(args[1])
			}
		case "qmp":
			if len(args) >= 3 {
				return qmp(args[1], args[2:])
			}
		case "index-offset":
			if len(args) == 4 {
				at, err := indexOffset(args[1], args[2], args[3])
				if err == nil {
					fmt.Println(at)
				}
				return err
			}
		case "early-rows":
			if len(args) == 2 {
				rows, unsealed, err := earlyRows(args[1])
				if err == nil {
					fmt.Println(rows, unsealed)
				}
				return err
			}
		case "gaps":
			if len(args) >= 5 {
				return gaps(os.Stdout, args[1], args[2], args[3], args[4:])
			}
		case "idle", "agent":
			// Bound the lifetime of the inert container used during agent removal.
			<-time.After(24 * time.Hour)
			return nil
		case "true":
			// A readiness probe runs this. Only a complete program answers it.
			return nil
		case "write":
			return writeRows()
		case "bench":
			if len(args) == 3 {
				samples, err := strconv.Atoi(args[2])
				if err != nil || samples < 1 || samples > 100000 {
					return errors.New("the samples must be 1 to 100000")
				}
				return bench(os.Stdout, args[1], samples)
			}
		case "import-plain":
			if len(args) == 4 {
				rows, err := strconv.Atoi(args[2])
				if err != nil {
					return err
				}
				each, err := strconv.Atoi(args[3])
				if err != nil {
					return err
				}
				if rows < 1 || each < 1 {
					return errors.New("the numbers must be 1 or more")
				}
				return importPlain(context.Background(), os.Stdout, args[1], rows, each)
			}
		case "tell":
			if len(args) == 2 {
				return tell("unix", tellSocket, args[1])
			}
		case "report-trickle":
			return reportTrickle(os.Stdin, os.Stdout)
		case "trickle", "import", "import-when-told", "behind-lock":
			var numbers []int
			for _, arg := range args[1:] {
				n, err := strconv.Atoi(arg)
				if err != nil || n < 1 || n > 1000000 {
					return errors.New("the numbers must be 1 to 1000000")
				}
				numbers = append(numbers, n)
			}
			if args[0] == "trickle" && len(numbers) == 1 {
				return runTrickle(time.Duration(numbers[0]) * time.Millisecond)
			}
			if strings.HasPrefix(args[0], "import") && (len(numbers) == 2 || len(numbers) == 3) {
				return runImport(numbers[0], numbers[1], append(numbers, numbers[0])[2], args[0] == "import-when-told")
			}
			if args[0] == "behind-lock" && len(numbers) == 2 {
				return runBehindLock(time.Duration(numbers[0])*time.Second, numbers[1])
			}
		case "caught-up":
			return catchUpNow(context.Background())
		case "control":
			if len(args) == 2 {
				return command(args[1])
			}
		case "switch":
			return new(segment).run()
		case "account":
			if len(args) != 4 {
				return errors.New("account needs a path and run ID")
			}
			l, err := net.Listen("tcp4", "127.0.0.1:19551")
			if err != nil {
				return err
			}
			prefix := "/" + args[2]
			mux := http.NewServeMux()
			mux.Handle(prefix+"/", http.StripPrefix(prefix, newAccount(args[1])))
			return serve(l, mux)
		case "check":
			return verify(args[1:])
		}
	}
	return errors.New("unknown command")
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, errViolation) {
			os.Exit(1)
		}
		log.Fatal(err)
	}
}
