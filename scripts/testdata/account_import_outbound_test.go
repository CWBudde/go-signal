// Copied into the pinned fork's test package by test-account-import-converter.sh.
package signalmeow_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cwbudde/mautrix-signal/pkg/libsignalgo"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/store"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/types"
	"github.com/google/uuid"
	"go.mau.fi/util/dbutil"
	_ "modernc.org/sqlite"
)

// Interrupt distribution immediately after the real protocol store writes
// the newly generated chain, before sending anything to a recipient.
type stopImportDistribution struct {
	store.SenderKeyStore
	id uuid.UUID
}

func (s *stopImportDistribution) StoreSenderKey(ctx context.Context, addr *libsignalgo.Address, id uuid.UUID, key *libsignalgo.SenderKeyRecord) error {
	if err := s.SenderKeyStore.StoreSenderKey(ctx, addr, id, key); err != nil {
		return err
	}
	s.id = id
	return errStopDistribution
}

func TestImportOutbound(t *testing.T) {
	ctx := t.Context()
	aci := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	old := uuid.MustParse("66666666-6666-4666-8666-666666666666")
	path := filepath.Join(os.Getenv("GOSIGNAL_CONVERTER_DIR"), "outbound", aci.String(), "account.db")
	root, err := dbutil.NewWithDialect("file:"+path+"?mode=rw", "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	device, err := store.NewStore(root, dbutil.NoopLogger).DeviceByACI(ctx, aci)
	if err != nil || device == nil {
		t.Fatal("open import", err)
	}
	master := libsignalgo.GroupMasterKey{1}
	group, err := master.GroupIdentifier()
	if err != nil {
		t.Fatal(err)
	}
	keys := &stopImportDistribution{SenderKeyStore: device.SenderKeyStore}
	info, err := keys.GetSenderKeyInfo(ctx, types.BytesToGroupIdentifier(group))
	if err != nil || info != nil {
		t.Fatal("inherited authorization", err)
	}
	own, err := device.ACIServiceID().Address(uint(device.DeviceID))
	if err != nil {
		t.Fatal(err)
	}
	prior, err := keys.LoadSenderKey(ctx, own, old)
	if err != nil || prior != nil {
		t.Fatal("inherited local chain", err)
	}
	// The fork supplies an eligible synthetic peer, session and endorsement.
	cli, peer, sec := senderTrustClient(t, &senderTrustStore{trusted: true})
	cli.Store.DeviceData = device.DeviceData
	cli.Store.SenderKeyStore = keys
	err = cli.SendWithSenderKeyForTest(ctx, group, []libsignalgo.ServiceID{peer}, sec)
	if !errors.Is(err, errStopDistribution) || keys.id == uuid.Nil || keys.id == old {
		t.Fatal("expected new distribution", err)
	}
	fresh, err := keys.LoadSenderKey(ctx, own, keys.id)
	if err != nil || fresh == nil {
		t.Fatal("missing fresh key", err)
	}
}
