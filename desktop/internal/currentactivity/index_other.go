//go:build !darwin

package currentactivity

type bundledIndex struct{}

func newBundledIndex(_ string) *bundledIndex { return &bundledIndex{} }
