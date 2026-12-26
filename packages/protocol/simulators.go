package protocol

// Simulators: the iOS simulators and Android emulators installed on the daemon's machine, which a client of its remote desktop may start and shut down. A running one is a device display of the remote desktop (RemoteDisplay.IsDevice).
const (
	MsgRemoteSimulatorsReq  = "remote_desktop.simulators.request"
	MsgRemoteSimulatorsResp = "remote_desktop.simulators.response"
	// MsgRemoteSimulatorSetReq starts or shuts down one. The answer comes at once and holds the list, in which it is RemoteSimulatorStarting or RemoteSimulatorStopping until it is done.
	MsgRemoteSimulatorSetReq  = "remote_desktop.simulator.set.request"
	MsgRemoteSimulatorSetResp = "remote_desktop.simulator.set.response"
)

// States of a simulator.
const (
	RemoteSimulatorOff      = "off"
	RemoteSimulatorStarting = "starting"
	RemoteSimulatorOn       = "on"
	RemoteSimulatorStopping = "stopping"
)

// RemoteSimulator is an installed simulator or emulator.
type RemoteSimulator struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// System is the system it runs, such as "iOS 27.0" or "Android API 36".
	System string `json:"system,omitempty"`
	State  string `json:"state"`
	// Started is set while one runs that this daemon started. Any other may be in use by a person or a program.
	Started bool `json:"started,omitempty"`
	// DisplayID is the display that shows it while it runs.
	DisplayID int `json:"displayId,omitempty"`
	// Failed says why it did not start or shut down when last asked to.
	Failed string `json:"failed,omitempty"`
}

// RemoteSimulatorList answers both requests.
type RemoteSimulatorList struct {
	Simulators []RemoteSimulator `json:"simulators"`
}

// RemoteSimulatorSetRequest starts simulator ID or shuts it down.
type RemoteSimulatorSetRequest struct {
	ID string `json:"id"`
	On bool   `json:"on"`
	// Foreign confirms that a simulator this daemon did not start is to be shut down, which is refused without it.
	Foreign bool `json:"foreign,omitempty"`
}
