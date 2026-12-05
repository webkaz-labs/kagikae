package cmd

import (
	"context"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type (
	chromeWindowPoint   struct{ X, Y float64 }
	chromeDisplayBounds struct {
		Origin chromeWindowPoint
		Size   chromeWindowPoint
	}
)

type chromeWindowAPI struct {
	trusted       func() bool
	application   func(int32) uintptr
	timeout       func(uintptr, float32) int32
	copyAttribute func(uintptr, uintptr, *uintptr) int32
	setAttribute  func(uintptr, uintptr, uintptr) int32
	performAction func(uintptr, uintptr) int32
	point         func(int32, *chromeWindowPoint) uintptr
	readPoint     func(uintptr, int32, *chromeWindowPoint) bool
	count         func(uintptr) int
	at            func(uintptr, int) uintptr
	equal         func(uintptr, uintptr) bool
	release       func(uintptr)
	mainDisplay   func() uint32
	displayBounds func(uint32) chromeDisplayBounds
}

var chromeWindowFunctions = sync.OnceValue(func() *chromeWindowAPI {
	ax, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	api := new(chromeWindowAPI)
	purego.RegisterLibFunc(&api.trusted, ax, "AXIsProcessTrusted")
	purego.RegisterLibFunc(&api.application, ax, "AXUIElementCreateApplication")
	purego.RegisterLibFunc(&api.timeout, ax, "AXUIElementSetMessagingTimeout")
	purego.RegisterLibFunc(&api.copyAttribute, ax, "AXUIElementCopyAttributeValue")
	purego.RegisterLibFunc(&api.setAttribute, ax, "AXUIElementSetAttributeValue")
	purego.RegisterLibFunc(&api.performAction, ax, "AXUIElementPerformAction")
	purego.RegisterLibFunc(&api.point, ax, "AXValueCreate")
	purego.RegisterLibFunc(&api.readPoint, ax, "AXValueGetValue")
	purego.RegisterLibFunc(&api.count, cf, "CFArrayGetCount")
	purego.RegisterLibFunc(&api.at, cf, "CFArrayGetValueAtIndex")
	purego.RegisterLibFunc(&api.equal, cf, "CFEqual")
	purego.RegisterLibFunc(&api.release, cf, "CFRelease")
	purego.RegisterLibFunc(&api.mainDisplay, cg, "CGMainDisplayID")
	purego.RegisterLibFunc(&api.displayBounds, cg, "CGDisplayBounds")
	return api
})

// Caller holds the existing foreground handoff deadline and AppKit thread.
func placeChromeApprovalWindow(ctx context.Context, target chromeForegroundProcess, uid uint32, name string, wait, allowed func() bool) {
	api := chromeWindowFunctions()
	if api == nil || !api.trusted() || ctx.Err() != nil || !sameChromeProcess(target, uid) {
		return
	}
	app := api.application(target.pid)
	if app == 0 {
		return
	}
	defer api.release(app)
	api.timeout(app, .15)
	windows := chromeAXAttribute("AXWindows")
	title, expectedTitle := chromeAXAttribute("AXTitle"), chromeAXAttribute(name)
	canWrite := func() bool {
		return ctx.Err() == nil && allowed() && sameChromeProcess(target, uid) && ctx.Err() == nil
	}
	for ctx.Err() == nil {
		var current uintptr
		if api.copyAttribute(app, windows, &current) == 0 && current != 0 {
			window, count := api.findNamedWindow(ctx, current, title, expectedTitle)
			if count == 1 && ctx.Err() == nil {
				api.moveToPrimary(window, canWrite)
				if canWrite() {
					main := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), true)
					api.setAttribute(window, chromeAXAttribute("AXMain"), uintptr(main))
				}
				if canWrite() {
					api.performAction(window, chromeAXAttribute("AXRaise"))
				}
			}
			api.release(current)
			if count > 0 {
				return
			}
		}
		if !wait() || !sameChromeProcess(target, uid) {
			return
		}
	}
}

func chromeAXAttribute(name string) uintptr {
	return uintptr(objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), name))
}

func (api *chromeWindowAPI) findNamedWindow(ctx context.Context, windows, title, expectedTitle uintptr) (uintptr, int) {
	var window uintptr
	count := 0
	for i, total := 0, api.count(windows); i < total && ctx.Err() == nil; i++ {
		candidate := api.at(windows, i)
		api.timeout(candidate, .15)
		var actualTitle uintptr
		if api.copyAttribute(candidate, title, &actualTitle) != 0 || actualTitle == 0 {
			continue
		}
		matches := api.equal(actualTitle, expectedTitle)
		api.release(actualTitle)
		if matches {
			window = candidate
			count++
		}
	}
	return window, count
}

func (api *chromeWindowAPI) moveToPrimary(window uintptr, allowed func() bool) {
	const axCGPoint = 1
	attribute := chromeAXAttribute("AXPosition")
	var value uintptr
	if api.copyAttribute(window, attribute, &value) != 0 || value == 0 {
		return
	}
	defer api.release(value)
	var position chromeWindowPoint
	if !api.readPoint(value, axCGPoint, &position) {
		return
	}
	main := api.displayBounds(api.mainDisplay())
	if main.Size.X <= 60 || main.Size.Y <= 72 {
		return
	}
	if position.X >= main.Origin.X && position.X < main.Origin.X+main.Size.X &&
		position.Y >= main.Origin.Y && position.Y < main.Origin.Y+main.Size.Y {
		return
	}
	request := api.point(axCGPoint, &chromeWindowPoint{X: main.Origin.X + 60, Y: main.Origin.Y + 72})
	if request != 0 {
		defer api.release(request)
		if allowed() {
			api.setAttribute(window, attribute, request)
		}
	}
}
