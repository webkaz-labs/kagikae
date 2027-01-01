package constants

// PinPluginMode is the user's Claude plugin policy for private directory pins.
type PinPluginMode string

const (
	PinPluginsOff  PinPluginMode = "off"
	PinPluginsAsk  PinPluginMode = "ask"
	PinPluginsAuto PinPluginMode = "auto"
)

// PinPluginState describes the selected plugin in a private directory pin.
type PinPluginState string

const (
	PinPluginOff      PinPluginState = "off"
	PinPluginReady    PinPluginState = "ready"
	PinPluginMissing  PinPluginState = "missing"
	PinPluginDisabled PinPluginState = "disabled"
	PinPluginStale    PinPluginState = "stale"
	PinPluginUnsafe   PinPluginState = "unsafe"
)

func (PinPluginMode) Tokens() []string { return Strings(PinPluginsOff, PinPluginsAsk, PinPluginsAuto) }

func (PinPluginState) Tokens() []string {
	return Strings(PinPluginOff, PinPluginReady, PinPluginMissing, PinPluginDisabled, PinPluginStale, PinPluginUnsafe)
}
