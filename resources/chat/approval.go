package chat

import (
	"context"
	"errors"
	"strconv"
)

var errToolDenied = errors.New("用户拒绝了本次调用")

type toolApproval struct {
	ctx    context.Context
	detail string
	reply  chan bool
}

func (m *Mod) confirmTool(ctx context.Context, detail string, report func(workerResult)) error {
	a := &toolApproval{ctx: ctx, detail: detail, reply: make(chan bool, 1)}
	report(workerResult{kind: "approval", approval: a})
	select {
	case allowed := <-a.reply:
		if allowed {
			return ctx.Err()
		}
		return errToolDenied
	case <-ctx.Done():
		return ctx.Err()
	case <-m.closed:
		return context.Canceled
	}
}

func (m *Mod) setToolApprovalMode(allowAll bool) {
	if m.loadingDir || m.settings.AllowAllTools == allowAll {
		return
	}
	settings := m.settings
	settings.AllowAllTools = allowAll
	if err := m.store.save(settings); err != nil {
		m.appendSystem(m.tr("approval.saveFailed", err))
		return
	}
	m.settings = settings
	m.renderToolApprovalMode()
	if allowAll {
		for _, chat := range m.chats {
			m.resolveToolApproval(chat, true)
		}
	}
}

func (m *Mod) renderToolApprovalMode() {
	allowAll := m.settings.AllowAllTools
	icon, label := "shield", m.tr("approval.ask")
	if allowAll {
		icon, label = "shield-orange", m.tr("approval.allowAll")
	}
	m.node("approval-icon").SetAttribute("src", iconPrefix+icon)
	m.node("approval-trigger").SetAttribute("aria-label", m.tr("approval.mode", label))
	m.node("approval-ask").SetAttribute("aria-pressed", strconv.FormatBool(!allowAll))
	m.node("approval-allow-all").SetAttribute("aria-pressed", strconv.FormatBool(allowAll))
	m.node("approval-ask-check").SetHidden(allowAll)
	m.node("approval-allow-all-check").SetHidden(!allowAll)
}

func (m *Mod) resolveToolApproval(chat *conversation, allowed bool) {
	a := chat.approval
	if a == nil {
		return
	}
	chat.approval = nil
	m.syncReplyStatus()
	if allowed && a.ctx.Err() == nil {
		chat.updateToolActivity(toolRunning, "")
		m.renderAnswer(chat)
	}
	a.reply <- allowed
	if chat == m.active {
		m.updateComposer()
	}
}
