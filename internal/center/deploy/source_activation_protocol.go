package deploy

import (
	"encoding/json"
	"time"

	"houfeng/internal/center/sourceretirement"
)

// SourceActivationInput is sent only over the controller's private pipe.
type SourceActivationInput struct {
	Action         string `json:"action"`
	RequestFile    string `json:"request_file"`
	RequestSHA256  string `json:"request_sha256"`
	ImageID        string `json:"image_id"`
	Address        string `json:"address"`
	ManifestSHA256 string `json:"manifest_sha256"`
	IntentSHA256   string `json:"intent_sha256"`
}

// SourceActivationEvidence contains the authenticated original handoff. ReaderURL
// is private pipe data and must never be copied to the durable controller intent.
type SourceActivationEvidence struct {
	Request              ComposeOfflineFenceRequest      `json:"request"`
	GuardIdentity        MaintenanceGuardIdentity        `json:"guard_identity"`
	AppIdentity          sourceretirement.DomainIdentity `json:"app_identity"`
	WitnessIdentity      sourceretirement.DomainIdentity `json:"witness_identity"`
	DeploymentID         string                          `json:"deployment_id"`
	RequestSHA256        string                          `json:"request_sha256"`
	SealSHA256           string                          `json:"seal_sha256"`
	PreparationSHA256    string                          `json:"preparation_sha256"`
	TargetSHA256         string                          `json:"target_sha256"`
	MaintenanceNetworkID string                          `json:"maintenance_network_id"`
	InventorySHA256      string                          `json:"inventory_sha256"`
	ImageID              string                          `json:"image_id"`
	CenterSHA256         string                          `json:"center_sha256"`
	ProcessorSHA256      string                          `json:"processor_sha256"`
	AdminSHA256          string                          `json:"admin_sha256"`
	ReaderURL            string                          `json:"reader_url"`
	Inventory            json.RawMessage                 `json:"inventory"`
	Revision             int64                           `json:"revision"`
	Center               []byte                          `json:"center"`
	Processor            []byte                          `json:"processor"`
}

// SourceActivationObservation reports one APP-clock observation of the exact pair.
type SourceActivationObservation struct {
	ManifestSHA256 string    `json:"manifest_sha256"`
	Opened         bool      `json:"opened"`
	Pending        bool      `json:"pending"`
	Live           bool      `json:"live"`
	UpdatedAt      time.Time `json:"updated_at"`
	Expiry         time.Time `json:"expiry"`
	DBTime         time.Time `json:"db_time"`
}

type SourceActivationOutput struct {
	Evidence    *SourceActivationEvidence    `json:"evidence,omitempty"`
	Observation *SourceActivationObservation `json:"observation,omitempty"`
	Ready       bool                         `json:"ready,omitempty"`
}
