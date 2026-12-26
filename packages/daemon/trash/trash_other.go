//go:build !js && (ios || android || (!darwin && !linux))

package trash

// Supported reports whether Move works on this system.
const Supported = false

func move(string) (Item, error) { return Item{}, ErrUnsupported }
