package types

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
)

// Messages whose bytes a reader of the chain can find.
//
// Some messages are data for parties that watch the chain from outside: a
// rollup's posted data is read by its watchers from the transactions that
// carry it. Such a message is only useful when its bytes are in a
// transaction body (or a stored x/group proposal) that a watcher reads. A
// message a contract, a precompile, a governance proposal or another module
// builds while executing exists in no transaction body; its effect lands in
// state without the bytes being anywhere a watcher looks.
//
// IsTxVisibleMessage reports whether msg is, by value, one of:
//   - the transaction's own top-level messages (WithTopLevelMessages);
//   - the message an x/group proposal execution is running
//     (WithGroupExecMessage, set by the group keeper for each message it
//     executes);
//   - a message carried inside an authz MsgExec that is itself one of the
//     above or carried the same way, at any nesting depth.
//
// A copy built by any other dispatcher is a different value and never
// matches. It reads no state and charges no gas.

type groupExecMessageKey struct{}

// WithGroupExecMessage returns ctx carrying msg as the message an x/group
// proposal execution is running. The group keeper calls it for each message
// it executes; a deeper dispatch inherits the value, but only msg itself
// matches it.
func WithGroupExecMessage(ctx sdk.Context, msg sdk.Msg) sdk.Context {
	return ctx.WithValue(groupExecMessageKey{}, msg)
}

// IsTxVisibleMessage reports whether msg's bytes are in a transaction body
// or an x/group proposal (see above).
func IsTxVisibleMessage(ctx sdk.Context, msg sdk.Msg) bool {
	if msg == nil || ctx.Context() == nil {
		return false
	}
	roots, _ := ctx.Value(topLevelMessagesKey{}).([]sdk.Msg)
	if g, ok := ctx.Value(groupExecMessageKey{}).(sdk.Msg); ok && g != nil {
		roots = append(append([]sdk.Msg(nil), roots...), g)
	}
	return carries(roots, msg, 0)
}

// maxVisibleNesting bounds the authz walk; the SDK's own message nesting is
// far shallower.
const maxVisibleNesting = 32

func carries(msgs []sdk.Msg, target sdk.Msg, depth int) bool {
	if depth > maxVisibleNesting {
		return false
	}
	for _, m := range msgs {
		if m == target {
			return true
		}
		exec, ok := m.(*authz.MsgExec)
		if !ok {
			continue
		}
		inner, err := exec.GetMessages()
		if err != nil {
			continue
		}
		if carries(inner, target, depth+1) {
			return true
		}
	}
	return false
}
