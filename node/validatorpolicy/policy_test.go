package validatorpolicy

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func fixture(t *testing.T, n int) (*State, Admission, []ed25519.PrivateKey) {
	t.Helper()
	s := &State{Version: Version, NetworkID: "teon-test"}
	var keys []ed25519.PrivateKey
	for i := 0; i < n; i++ {
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
		s.Validators = append(s.Validators, Validator{PublicKey: base64.StdEncoding.EncodeToString(pub), Power: AdmissionPower})
	}
	Sort(s.Validators)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := Admission{NetworkID: s.NetworkID, Sequence: 1, ExpiresHeight: 100, PublicKey: base64.StdEncoding.EncodeToString(pub), Power: AdmissionPower}
	message, err := a.SignBytes()
	if err != nil {
		t.Fatal(err)
	}
	a.Proof = base64.StdEncoding.EncodeToString(ed25519.Sign(key, append([]byte("candidate/"), message...)))
	return s, a, keys
}

func approve(a Admission, keys ...ed25519.PrivateKey) Admission {
	a.Approvals = nil
	message, _ := a.SignBytes()
	for _, key := range keys {
		a.Approvals = append(a.Approvals, Approval{
			PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)),
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, message)),
		})
	}
	return a
}

func TestAdmissionRequiresSupermajorityAndDelayedActivation(t *testing.T) {
	s, a, keys := fixture(t, 2)
	if err := s.Clone().Apply(approve(a, keys[0]), 10); err == nil {
		t.Fatal("one of two validators admitted a candidate")
	}
	if err := s.Apply(approve(a, keys...), 10); err != nil {
		t.Fatal(err)
	}
	if len(s.Validators) != 2 || s.Pending == nil || s.Pending.ActivateHeight != 12 {
		t.Fatal("validator activated too early")
	}
	s.Advance(11)
	if len(s.Validators) != 2 {
		t.Fatal("activation happened at H+1")
	}
	s.Advance(12)
	if len(s.Validators) != 3 || s.Pending != nil || s.Sequence != 1 {
		t.Fatal("validator failed to activate at H+2")
	}
	if err := s.Apply(approve(a, keys...), 13); err == nil {
		t.Fatal("replayed admission accepted")
	}
}

func TestAdmissionRejectsTamperingAndInsufficientVotingPower(t *testing.T) {
	s, a, keys := fixture(t, 4)
	if err := s.Clone().Apply(approve(a, keys[:2]...), 10); err == nil {
		t.Fatal("two of four validators admitted a candidate")
	}
	valid := approve(a, keys[:3]...)
	if err := s.Clone().Apply(valid, 10); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*Admission)
	}{
		{"wrong network", func(a *Admission) { a.NetworkID = "other-network" }},
		{"wrong sequence", func(a *Admission) { a.Sequence++ }},
		{"modified power", func(a *Admission) { a.Power++ }},
		{"missing proof", func(a *Admission) { a.Proof = "" }},
		{"duplicate approval", func(a *Admission) { a.Approvals = append(a.Approvals, a.Approvals[0]) }},
		{"bad approval", func(a *Admission) { a.Approvals[0].Signature = "AAAA" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := valid
			changed.Approvals = append([]Approval(nil), valid.Approvals...)
			test.mutate(&changed)
			if err := s.Clone().Apply(changed, 10); err == nil {
				t.Fatal("invalid admission accepted")
			}
		})
	}
	if err := s.Clone().Apply(valid, 101); err == nil {
		t.Fatal("expired admission accepted")
	}
}
