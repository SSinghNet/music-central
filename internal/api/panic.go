package api

import (
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
)

var ErrPanic = errors.New("panic")

type panicError struct {
	text  string
	stack []byte
}

func (e *panicError) Error() string        { return "panic: " + e.text }
func (e *panicError) Is(target error) bool { return target == ErrPanic }

func RecoverTo(err *error) {
	value := recover()
	if value == nil {
		return
	}
	text := fmt.Sprintf("a value of type %T", value)
	if failure, ok := value.(runtime.Error); ok {
		text = failure.Error()
	}
	*err = &panicError{text: text, stack: debug.Stack()}
}

func Stack(err error) string {
	var failure *panicError
	if !errors.As(err, &failure) {
		return ""
	}
	return "\n" + string(failure.stack)
}
