package agents

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"google.golang.org/protobuf/proto"
)

// previewTTL is how long a preview may be opened.
const previewTTL = 30 * time.Minute

// signer binds a preview to the user and the exact change: Open accepts only a token that Preview issued for the
// same caller and the same spec, so a PR can never contain files nobody looked at.
type signer struct {
	key []byte
	now func() time.Time
}

var errBadToken = errors.New("the preview token is missing, expired or belongs to a different change; preview the change again")

func (s *signer) mac(user uuid.UUID, spec *harnessv1.AgentChangeSpec, expiry int64) ([]byte, error) {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(spec)
	if err != nil {
		return nil, err
	}
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte("agents.preview\x00"))
	h.Write(user[:])
	var e [8]byte
	binary.BigEndian.PutUint64(e[:], uint64(expiry))
	h.Write(e[:])
	h.Write(b)
	return h.Sum(nil), nil
}

func (s *signer) issue(user uuid.UUID, spec *harnessv1.AgentChangeSpec) (string, error) {
	expiry := s.now().Add(previewTTL).Unix()
	mac, err := s.mac(user, spec, expiry)
	if err != nil {
		return "", err
	}
	var e [8]byte
	binary.BigEndian.PutUint64(e[:], uint64(expiry))
	return base64.RawURLEncoding.EncodeToString(append(e[:], mac...)), nil
}

func (s *signer) verify(token string, user uuid.UUID, spec *harnessv1.AgentChangeSpec) error {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 8+sha256.Size {
		return errBadToken
	}
	expiry := int64(binary.BigEndian.Uint64(raw[:8]))
	if s.now().Unix() > expiry {
		return errBadToken
	}
	want, err := s.mac(user, spec, expiry)
	if err != nil || !hmac.Equal(want, raw[8:]) {
		return errBadToken
	}
	return nil
}
