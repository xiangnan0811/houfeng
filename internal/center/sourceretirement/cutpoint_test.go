package sourceretirement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCapturePreparePrefixCanonical(t *testing.T) {
	inventory := RecoveryInventory{State: Observation{Generation: 3}}
	high, count, digest, err := capturePreparePrefix(inventory)
	if err != nil || high != 0 || count != 0 || digest != sha256.Sum256(nil) {
		t.Fatalf("empty prefix = %d, %d, %x, %v", high, count, digest, err)
	}
	terminal := testTerminal(t)
	var first, second [32]byte
	for i := range first {
		first[i], second[i] = 0x11, 0x22
	}
	inventory.Prepares = []Prepare{
		{ID: "one", Sequence: 2, Source: terminal.Source, OriginGeneration: 1, Fingerprint: first},
		{ID: "two", Sequence: 7, Source: terminal.Source, OriginGeneration: 3, Fingerprint: second},
	}
	high, count, digest, err = capturePreparePrefix(inventory)
	if err != nil || high != 7 || count != 2 || hex.EncodeToString(digest[:]) != "22c94742594469aff66810b5c42363b0a42565a023109f2e87882aff04efad95" {
		t.Fatalf("prefix = %d, %d, %x, %v", high, count, digest, err)
	}
	inventory.Prepares[1].Sequence = 2
	if _, _, _, err := capturePreparePrefix(inventory); !errors.Is(err, ErrInvalidTerminal) {
		t.Fatalf("unordered prefix error = %v", err)
	}
}

func TestRecoveryCaptureValidateInventoryPrefix(t *testing.T) {
	first := testTerminal(t)
	first.Sequence, first.PreviousHash = 1, [32]byte{}
	firstHash, err := TerminalHash(first)
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.Sequence, second.PreviousHash = 2, firstHash
	second.RetirementID, second.Source.ID = "retirement_2", "vps_1111111111111111"
	secondHash, err := TerminalHash(second)
	if err != nil {
		t.Fatal(err)
	}
	inventory := RecoveryInventory{
		State: Observation{Domain: first.Domain, Generation: 8, HeadSequence: 2, HeadHash: secondHash},
		Prepares: []Prepare{
			{ID: first.RetirementID, Sequence: 2, Source: first.Source, OriginGeneration: 7, Fingerprint: [32]byte{1}},
			{ID: second.RetirementID, Sequence: 7, Source: second.Source, OriginGeneration: 7, Fingerprint: [32]byte{2}},
		},
		Terminals: []Terminal{first, second},
	}
	high, count, digest, err := capturePreparePrefix(inventory)
	if err != nil {
		t.Fatal(err)
	}
	capture := RecoveryCapture{Generation: 7, Witness: first.Domain, DeploymentID: first.Source.DeploymentID,
		PrepareHighWater: high, PrepareCount: count, PrepareDigest: digest, TerminalSequence: 1, TerminalHash: firstHash}
	if err := capture.ValidateInventoryPrefix(inventory); err != nil {
		t.Fatalf("valid captured prefix: %v", err)
	}
	cases := map[string]func(*RecoveryCapture, *RecoveryInventory){
		"domain":             func(_ *RecoveryCapture, i *RecoveryInventory) { i.State.Domain.Epoch++ },
		"generation":         func(_ *RecoveryCapture, i *RecoveryInventory) { i.State.Generation++ },
		"prepare generation": func(_ *RecoveryCapture, i *RecoveryInventory) { i.Prepares[0].OriginGeneration++ },
		"prepare deployment": func(_ *RecoveryCapture, i *RecoveryInventory) {
			i.Prepares[0].Source.DeploymentID = "dp-" + strings.Repeat("d", 64)
		},
		"prepare fingerprint": func(_ *RecoveryCapture, i *RecoveryInventory) { i.Prepares[0].Fingerprint[0]++ },
		"high water":          func(c *RecoveryCapture, _ *RecoveryInventory) { c.PrepareHighWater++ },
		"head hash":           func(c *RecoveryCapture, _ *RecoveryInventory) { c.TerminalHash[0]++ },
		"missing terminal":    func(c *RecoveryCapture, _ *RecoveryInventory) { c.TerminalSequence = 3 },
		"nonzero genesis":     func(c *RecoveryCapture, _ *RecoveryInventory) { c.TerminalSequence = 0 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c, i := capture, inventory
			i.Prepares = append([]Prepare(nil), inventory.Prepares...)
			mutate(&c, &i)
			if err := c.ValidateInventoryPrefix(i); !errors.Is(err, ErrInvalidTerminal) {
				t.Fatalf("expected invalid terminal, got %v", err)
			}
		})
	}
	capture.TerminalSequence, capture.TerminalHash = 0, [32]byte{}
	if err := capture.ValidateInventoryPrefix(inventory); err != nil {
		t.Fatalf("valid zero prefix: %v", err)
	}
}

func TestBeginExactRecoveryRejectsMismatchedDomains(t *testing.T) {
	witness := DomainIdentity{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "1", DatabaseOID: 10, DatabaseName: "witness", Epoch: 1}
	application := DomainIdentity{ID: "rd-" + strings.Repeat("b", 64), SystemIdentifier: "2", DatabaseOID: 11, DatabaseName: "app", Epoch: 3}
	capture := RecoveryCapture{CaptureID: "12345678-1234-1234-1234-123456789abc", Generation: 4,
		DeploymentID: "dp-" + strings.Repeat("c", 64), Witness: witness, Application: application, Purpose: "final_transfer",
		PrepareDigest: sha256.Sum256(nil)}
	target := DomainIdentity{ID: application.ID, SystemIdentifier: "3", DatabaseOID: 12, DatabaseName: "app", Epoch: 4}
	authority := &Authority{pool: &pgxpool.Pool{}, expected: witness}
	cases := map[string]func(*RecoveryCapture, *DomainIdentity){
		"wrong target logical identity": func(_ *RecoveryCapture, d *DomainIdentity) { d.ID = witness.ID },
		"wrong target epoch":            func(_ *RecoveryCapture, d *DomainIdentity) { d.Epoch++ },
		"source system reused":          func(_ *RecoveryCapture, d *DomainIdentity) { d.SystemIdentifier = application.SystemIdentifier },
		"witness system reused":         func(_ *RecoveryCapture, d *DomainIdentity) { d.SystemIdentifier = witness.SystemIdentifier },
		"capture witness substituted":   func(c *RecoveryCapture, _ *DomainIdentity) { c.Witness.DatabaseOID++ },
		"ordinary backup":               func(c *RecoveryCapture, _ *DomainIdentity) { c.Purpose = "backup" },
		"noncanonical UUID":             func(c *RecoveryCapture, _ *DomainIdentity) { c.CaptureID = strings.ToUpper(c.CaptureID) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c, d := capture, target
			mutate(&c, &d)
			_, err := authority.BeginExactRecovery(context.Background(), "recovery_1", [32]byte{}, "recovery_role", c, d)
			if !errors.Is(err, ErrInvalidTerminal) {
				t.Fatalf("BeginExactRecovery() error = %v", err)
			}
		})
	}
}
