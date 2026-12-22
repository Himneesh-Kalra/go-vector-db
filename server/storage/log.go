package storage

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
)

// logFile is the part of *os.File that a walLog writes through.
type logFile interface {
	io.WriterAt
	Sync() error
	Truncate(size int64) error
	Close() error
}

// walLog is a table's write-ahead log. Its owner orders the calls.
type walLog struct {
	f      logFile
	size   int64 // end of the last good record
	broken error // set when the file may end in a record that was not confirmed
}

// openLog opens or creates the log at path and passes its records to apply.
// An unfinished last record is saved to path.cut and removed. A log that is
// damaged in any other way is left as it is.
func openLog(path string, apply func(op)) (*walLog, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}
	l := &walLog{f: f}
	if err := l.recover(f, path, apply); err != nil {
		f.Close()
		return nil, err
	}
	return l, nil
}

func (l *walLog) recover(f *os.File, path string, apply func(op)) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	end, torn, err := scan(bufio.NewReaderSize(f, 1<<20), info.Size(), apply)
	if err != nil {
		return err
	}
	if torn && end < info.Size() {
		log.Printf("%s: removing %d bytes of an unfinished write, saved to %s.cut", path, info.Size()-end, path)
		if err := saveTail(f, end, info.Size(), path+".cut"); err != nil {
			return fmt.Errorf("save unfinished write: %w", err)
		}
	}
	l.size = end
	if end == 0 {
		return l.reset()
	}
	if torn {
		return l.cutTo(end)
	}
	return nil
}

func saveTail(f io.ReaderAt, from, to int64, path string) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.NewSectionReader(f, from, to-from))
	return errors.Join(err, out.Sync(), out.Close())
}

func (l *walLog) cutTo(size int64) error {
	if err := l.f.Truncate(size); err != nil {
		return err
	}
	return l.f.Sync()
}

// append writes one record and returns once it is on disk. On failure the log is
// cut back, or refuses further writes if that fails too.
func (l *walLog) append(payload []byte) error {
	if l.broken != nil {
		return fmt.Errorf("table is read-only until restart: %w", l.broken)
	}
	if len(payload) > maxPayload {
		return fmt.Errorf("write of %d bytes is over the limit of %d", len(payload), maxPayload)
	}
	record := frame(payload)
	_, err := l.f.WriteAt(record, l.size)
	if err == nil {
		err = l.f.Sync()
	}
	if err != nil {
		if cutErr := l.cutTo(l.size); cutErr != nil {
			l.broken = cutErr
		}
		return err
	}
	l.size += int64(len(record))
	return nil
}

// reset empties the log.
func (l *walLog) reset() error {
	err := l.f.Truncate(0)
	if err == nil {
		_, err = l.f.WriteAt([]byte(fileMagic), 0)
	}
	if err == nil {
		err = l.f.Sync()
	}
	if err != nil {
		l.broken = err
		return err
	}
	l.size = int64(len(fileMagic))
	return nil
}

func (l *walLog) close() error { return l.f.Close() }
