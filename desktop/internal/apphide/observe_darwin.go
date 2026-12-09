package apphide

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego/objc"
)

func observeNative(fn func()) (func(), error) {
	center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(objc.RegisterName("defaultCenter"))
	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "NSApplicationDidHideNotification")
	if center == 0 || app == 0 || name == 0 {
		return nil, errors.New("application hide observer unavailable")
	}
	var block objc.Block
	block = objc.NewBlock(func(_ objc.Block, _ objc.ID) {
		// Disposing the owner may remove this observer from inside its callback.
		// Keep the block alive until the native invocation has returned.
		held := block.Copy()
		defer held.Release()
		fn()
	})
	token := center.Send(objc.RegisterName("addObserverForName:object:queue:usingBlock:"), name, app, objc.ID(0), block)
	if token == 0 {
		block.Release()
		return nil, errors.New("application hide observer unavailable")
	}
	token.Send(objc.RegisterName("retain"))
	return sync.OnceFunc(func() {
		center.Send(objc.RegisterName("removeObserver:"), token)
		token.Send(objc.RegisterName("release"))
		block.Release()
	}), nil
}
