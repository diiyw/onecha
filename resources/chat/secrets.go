package chat

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/diiyw/onecha/resources/chat/host"
)

type secretRequest struct {
	kind    host.Kind
	id      string
	key     string
	channel providerChannel
}

func (s *store) secretPath(id string) string {
	return filepath.Join(filepath.Dir(s.path), "secrets", fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
}

func (s *store) saveSecret(id, key string) error {
	return writeSettingsFile(s.secretPath(id), []byte(key), 0o700)
}

func (m *Mod) loadActiveSecret() {
	if channel := m.settings.activeProvider(); channel.ID != "" {
		m.loadSecret(channel.secretID())
	}
}

func (m *Mod) loadSecret(id string) {
	if _, loaded := m.secrets[id]; loaded {
		return
	}
	if !host.Available() {
		key, err := os.ReadFile(m.store.secretPath(id))
		if err == nil {
			m.secrets[id] = string(key)
		}
		return
	}
	m.queueSecret(secretRequest{kind: host.KindSecretGet, id: id})
}

func (m *Mod) removeSecret(id string) {
	delete(m.secrets, id)
	if host.Available() {
		m.queueSecret(secretRequest{kind: host.KindSecretDelete, id: id})
	} else {
		_ = os.Remove(m.store.secretPath(id))
	}
}

func (m *Mod) queueSecret(request secretRequest) {
	m.secretQueue = append(m.secretQueue, request)
	m.startSecretRequest()
}

// The native bridge can carry only one command at a time, including file picks.
func (m *Mod) startSecretRequest() {
	for m.hostPoll == 0 && len(m.secretQueue) > 0 {
		request := m.secretQueue[0]
		m.secretQueue[0] = secretRequest{}
		m.secretQueue = m.secretQueue[1:]
		name := "onecha.apiKey"
		if request.id != string(protocolOpenAI) {
			name += "." + request.id
		}
		if request.kind == host.KindSecretGet {
			if _, loaded := m.secrets[request.id]; loaded {
				continue
			}
		}
		if request.kind == host.KindSecretSet {
			name += "\n" + request.key
		}
		m.hostPoll = host.Issue(request.kind, name)
		if m.hostPoll != 0 {
			m.hostSecret = &request
		}
	}
}

func (m *Mod) applySecretResult(request secretRequest, result host.Result) {
	switch request.kind {
	case host.KindSecretGet:
		if result.Err == nil && slices.ContainsFunc(m.settings.Channels, func(channel providerChannel) bool { return channel.secretID() == request.id }) {
			m.secrets[request.id] = string(result.Data)
		}
	case host.KindSecretSet:
		m.setProviderSaving(false)
		if result.Err != nil {
			m.setProviderStatus(m.tr("providers.keySaveFailed", result.Err))
			return
		}
		m.commitProvider(request.channel, request.key)
	}
}
