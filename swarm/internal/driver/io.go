// Package driver contains the local Swarm driver wire format helpers.
package driver

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
	"os"
	"path/filepath"
	"regexp"
)

var keyPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)

func Main(call func(string, swarm.Job) (swarm.Report, error)) {
	if len(os.Args) != 2 || (os.Args[1] != "ensure" && os.Args[1] != "inspect") {
		Fail(errors.New("usage: driver ensure|inspect"))
	}
	var j swarm.Job
	if err := json.NewDecoder(os.Stdin).Decode(&j); err != nil {
		Fail(err)
	}
	if !keyPattern.MatchString(j.Key) || !filepath.IsAbs(j.Project) || !filepath.IsAbs(j.Control) || j.Action == "" || j.Mission == "" {
		Fail(errors.New("invalid driver request"))
	}
	report, err := call(os.Args[1], j)
	if err != nil {
		Fail(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		Fail(err)
	}
}

func Fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }

func Write(path string, v any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".receipt-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(v); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
