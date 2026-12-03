//go:build !linux && !darwin

package shelltool

import "os"

// readOutput reads the command's output from the pipe and hands each piece
// to take, until the pipe ends or is closed.
func (j *job) readOutput(pipe *os.File, buf []byte) {
	for {
		n, err := pipe.Read(buf)
		if n > 0 {
			j.intake.Lock()
			j.take(pipe, buf[:n])
			j.intake.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// pipeState cannot say, on this system, how the pipe stands. Callers then
// go by how long the output takes to end.
func (j *job) pipeState() (waiting bool, taken int64, writers, known bool) {
	return false, 0, false, false
}
