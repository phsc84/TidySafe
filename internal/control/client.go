package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"
)

// ErrUnreachable says that no daemon answers on the socket (CLI exit code 3, §17.3).
var ErrUnreachable = errors.New("control: daemon not reachable")

var callID atomic.Int64

// Call sends one command and returns the raw result. An answer with ok=false is returned as
// *Error; a socket that cannot be dialed is ErrUnreachable. The context bounds the whole call
// (the daemon itself answers "timeout" after HandlerTimeout).
func Call(ctx context.Context, socket, cmd string, args any) (json.RawMessage, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(HandlerTimeout + 5*time.Second)
	if dl, ok := ctx.Deadline(); ok {
		deadline = dl
	}
	conn.SetDeadline(deadline)

	req := Request{ID: "c" + strconv.FormatInt(callID.Add(1), 10), Cmd: cmd}
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("control: %w", err)
		}
		req.Args = b
	}
	line, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, fmt.Errorf("control: send: %w", err)
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return nil, fmt.Errorf("control: read answer: %w", err)
	}
	if !resp.OK {
		if resp.Error == nil {
			return nil, Errorf(CodeInternal, "answer without error")
		}
		return nil, resp.Error
	}
	return resp.Result, nil
}
