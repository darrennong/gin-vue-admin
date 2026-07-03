package rs232

import "time"

type RelayConfig struct {
	DeviceListen string `json:"deviceListen"`
}

type RelayEndpoint struct {
	Role      string    `json:"role"`
	Remote    string    `json:"remote"`
	Connected bool      `json:"connected"`
	Since     time.Time `json:"since"`
}

type RelayFrame struct {
	Time      time.Time `json:"time"`
	Direction string    `json:"direction"`
	Length    int       `json:"length"`
	Hex       string    `json:"hex"`
	Ascii     string    `json:"ascii"`
	Truncated bool      `json:"truncated"`
}

type DirectUpgradeStatus struct {
	Running      bool       `json:"running"`
	FileName     string     `json:"fileName"`
	Size         int        `json:"size"`
	Protocol     string     `json:"protocol"`
	Address      int        `json:"address"`
	Stage        string     `json:"stage"`
	Progress     int        `json:"progress"`
	SentBytes    int        `json:"sentBytes"`
	SentPackets  int        `json:"sentPackets"`
	TotalPackets int        `json:"totalPackets"`
	StartedAt    *time.Time `json:"startedAt"`
	CompletedAt  *time.Time `json:"completedAt"`
	LastError    string     `json:"lastError"`
	LastResponse string     `json:"lastResponse"`
}

type SavedUpgradeBin struct {
	Ready    bool       `json:"ready"`
	FileName string     `json:"fileName"`
	Size     int        `json:"size"`
	Protocol string     `json:"protocol"`
	Address  int        `json:"address"`
	SavedAt  *time.Time `json:"savedAt"`
}

type RelayStatus struct {
	Running      bool                `json:"running"`
	DeviceListen string              `json:"deviceListen"`
	StartedAt    *time.Time          `json:"startedAt"`
	Device       RelayEndpoint       `json:"device"`
	Bytes        map[string]int64    `json:"bytes"`
	Frames       []RelayFrame        `json:"frames"`
	Upgrade      DirectUpgradeStatus `json:"upgrade"`
	SavedBin     SavedUpgradeBin     `json:"savedBin"`
	LastError    string              `json:"lastError"`
}
