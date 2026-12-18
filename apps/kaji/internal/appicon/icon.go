package appicon

const Default = "ice"

var Names = [...]string{Default, "mint", "sunset", "iris", "midnight", "classic"}

func Name(value string) string {
	for _, name := range Names {
		if value == name {
			return value
		}
	}
	return Default
}
