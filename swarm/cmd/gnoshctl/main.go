// gnoshctl drives Gnosh through subprocesses. Run each command in the project.
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

const usage = "gnoshctl stream | start NAME PROMPT | find NAME | events ID | pending ID | answer ID TICKET allow|deny | stop ID | resume ID PROMPT | mem [show NAME | log N]"

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "stream":
		if len(args) == 1 {
			cmd := gnosh("-p", "--input-format=stream-json", "--output-format=stream-json", "--replay-user-messages")
			cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
			return cmd.Run()
		}
	case "start":
		if len(args) == 3 {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			b[6], b[8] = b[6]&15|64, b[8]&63|128
			id := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
			return launch(id, args[2], "--session-id="+id, "--name="+args[1])
		}
	case "find":
		if len(args) == 2 {
			return find(args[1])
		}
	case "mem":
		cmd := gnosh(args...)
		cmd.Stdout = os.Stdout
		return cmd.Run()
	}
	if len(args) < 2 || !uuid.MatchString(args[1]) {
		return errors.New(usage)
	}
	id := args[1]
	switch args[0] {
	case "resume":
		if len(args) == 3 {
			return launch(id, args[2], "--resume="+id)
		}
	case "events":
		if len(args) == 2 {
			return events(id)
		}
	case "stop":
		if len(args) == 2 {
			cmd := gnosh("stop", id)
			cmd.Stdout = os.Stdout
			return cmd.Run()
		}
	case "channel":
		if len(args) == 3 {
			return channel(id, args[2])
		}
	case "pending":
		if len(args) == 2 {
			return pending(id)
		}
	case "answer":
		if len(args) == 4 && (args[3] == "allow" || args[3] == "deny") {
			return answer(id, args[2], args[3])
		}
	}
	return errors.New(usage)
}

func gnosh(args ...string) *exec.Cmd {
	bin := os.Getenv("GNOSHCTL_BIN")
	if bin == "" {
		bin = "gnosh"
	}
	cmd := exec.Command(bin, args...)
	cmd.Stderr = os.Stderr
	return cmd
}

func launch(id, prompt string, flags ...string) error {
	dir, err := controlDir()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	server := map[string]any{"command": exe, "args": []string{"channel", id, dir}}
	config, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"control": server}})
	if err != nil {
		return err
	}
	args := []string{"--bg", "--output-format=stream-json", "--channels=server:control", "--mcp-config=" + string(config)}
	args = append(args, flags...)
	if err := gnosh(append(args, "--", prompt)...).Run(); err != nil {
		return err
	}
	fmt.Println(id)
	return nil
}

func find(name string) error {
	cwd, err := filepath.Abs(".")
	if err == nil {
		cwd, err = filepath.EvalSymlinks(cwd)
	}
	if err != nil {
		return err
	}
	out, err := gnosh("agents", "--json", "--all", "--cwd", cwd).Output()
	if err != nil {
		return err
	}
	var rows []struct{ SessionID, Name, Cwd string }
	if err := json.Unmarshal(out, &rows); err != nil {
		return err
	}
	var ids []string
	for _, row := range rows {
		if row.Name == name && row.Cwd == cwd && uuid.MatchString(row.SessionID) {
			ids = append(ids, row.SessionID)
		}
	}
	if len(ids) != 1 {
		return fmt.Errorf("%q matched %d sessions in %s", name, len(ids), cwd)
	}
	fmt.Println(ids[0])
	return nil
}

// A background log mixes the child's JSON events with diagnostics and launch
// headers. Only forward event envelopes for this exact session.
func events(id string) error {
	cmd := gnosh("logs", "--follow", id)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewReader(out)
	for {
		line, readErr := lines.ReadBytes('\n')
		var ev struct {
			Type    string
			Session string `json:"session_id"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Type != "" && ev.Session == id {
			if _, err := os.Stdout.Write(line); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
		}
		if readErr != nil {
			waitErr := cmd.Wait()
			if readErr != io.EOF {
				return readErr
			}
			return waitErr
		}
	}
}
