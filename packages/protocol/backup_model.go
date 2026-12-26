package protocol

import (
	"errors"
	"fmt"
	"slices"
)

// MaxBackupModels keeps a turn that no model can run from going through a long list.
const MaxBackupModels = 5

// BackupModel is a model that goes on with a turn whose own model fails for good. An empty Model is the provider's default.
type BackupModel struct {
	Provider string `json:"provider" yaml:"provider"`
	Model    string `json:"model,omitempty" yaml:"model,omitempty"`
}

// ModelHandover details the row of a turn that another model goes on with; clients render it in their language instead of the row's English text. The providers are in the row's FromProvider and ToProvider.
type ModelHandover struct {
	FromModel string `json:"fromModel,omitempty"`
	ToModel   string `json:"toModel,omitempty"`
	// Error is what the agent reported when its model failed.
	Error string `json:"error,omitempty"`
}

// HandoverText is the English text of the row, which clients that do not know ModelHandover show.
func HandoverText(from, to BackupModel, cause string) string {
	return fmt.Sprintf("%s stopped, and %s goes on: %s", from, to, cause)
}

func (b BackupModel) String() string {
	if b.Model == "" {
		return b.Provider
	}
	return b.Provider + " · " + b.Model
}

// ValidateBackupModels checks the list of backup models.
func ValidateBackupModels(list []BackupModel) error {
	if len(list) > MaxBackupModels {
		return fmt.Errorf("at most %d backup models are allowed, got %d", MaxBackupModels, len(list))
	}
	for i, b := range list {
		if b.Provider == "" {
			return errors.New("a backup model needs a provider")
		}
		if slices.Contains(list[:i], b) {
			return fmt.Errorf("backup model %s is listed twice", b)
		}
	}
	return nil
}
