package chat

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"

	"github.com/diiyw/oneach/resources/chat/host"
)

// workerResult carries a reply event or a job for the Onix thread.
type workerResult struct {
	fileDone     func()
	thumbnail    *thumbnail
	approval     *toolApproval
	retry        *retryConfirmation
	activity     toolActivity
	kind         string
	err          error
	chat         *conversation
	completionID uint64
	id           string
	reasoning    string
	text         string
	generated    []generatedImage
	stopped      bool
	toolStatus   toolStatus
	tools        []tool
	plugin       Plugin
	models       []string
	request      uint64
	update       *appRelease
	summary      contextSummary
	toolSummary  contextSummary
	compaction   compactionStatus
	clipboard    func(bool)
	copied       bool
}

// Mod owns the chat surface, its state, and the single-threaded UI updates.
// replyMu serializes worker changes to conversations with Onix callbacks.
// Only the Onix thread renders, even when the worker finishes a turn.
type Mod struct {
	workspace        *workspaceView
	projects         projectUI
	filesRecent      bool
	webBackend       scene.WebViewBackend
	linkID           uint64
	hostDone         func(host.Result)
	context          *module.Context
	document         module.HTMLNode
	store            *store
	llm              *llmClient
	download         *http.Client
	images           *attachmentImages
	results          chan workerResult
	replyMu          sync.Mutex
	replyEvents      *replyEvents
	replyUI          replyChanges
	background       atomic.Pointer[backgroundRun]
	noticesAsked     bool
	wake             func()
	hostPoll         uint64
	clipboardDone    func(bool)
	closed           chan struct{}
	loadingDir       bool
	settings         Settings
	chats            []*conversation
	active           *conversation
	blank            *conversation
	answerView       *view
	reasoningViews   map[string]*reasoningView
	toolViews        map[string]*toolView
	toolGroups       map[string]*toolGroupView
	compactionViews  map[module.HTMLNode]compactionStatus
	userMessageViews map[int]*userMessageView
	messageEditor    *messageEditor
	messageText      map[module.HTMLNode]string
	selection        *messageSelection
	selectionPress   *selectionPress
	scrollTranscript bool
	values           map[string]string
	secrets          map[string]string
	secretQueue      []secretRequest
	hostSecret       *secretRequest
	providerDraft    providerDraft
	modelRequest     uint64
	modelChoices     []modelChoice

	providerSwipe rowSwipe

	pluginDiscoveries map[string]pluginDiscovery
	pluginDiscoveryID uint64
	pluginPackageForm bool
	pluginDownload    context.CancelFunc
	pluginDownloadID  uint64
	pendingPlugin     *Plugin

	startupPluginsPending bool
	updates               updateState

	picker           composerPicker
	attachOpen       bool
	drawerPage       drawerPage
	closing          *overlayExit
	historyLoaded    bool
	historyDay       time.Time
	historyZone      host.TimeZone
	historyNextCheck time.Time
	historyQuery     string
	historySwipe     rowSwipe
	dragging         bool
	dragStart        float32
	dragSamples      []drawerSample
}

func (m *Mod) Install(c *module.Context) error {
	document, err := module.HTML(c, c.Root())
	if err != nil {
		return err
	}
	m.context = c
	m.document = document
	m.store = newStore()
	m.llm = newLLMClient()
	m.download = newDownloadClient()
	m.images = newAttachmentImages(m.submit)
	m.results = make(chan workerResult, 32)
	m.settings = m.store.load()
	m.updates.startupPending = releaseVersionCode(appVersion) != 0
	m.pluginDiscoveries = make(map[string]pluginDiscovery)
	m.blank = &conversation{project: m.settings.ActiveProject}
	m.active = m.blank
	m.renderProjectTitle()
	m.reasoningViews = make(map[string]*reasoningView)
	m.toolViews = make(map[string]*toolView)
	m.toolGroups = make(map[string]*toolGroupView)
	m.compactionViews = make(map[module.HTMLNode]compactionStatus)
	m.userMessageViews = make(map[int]*userMessageView)
	m.messageText = make(map[module.HTMLNode]string)
	m.closed = make(chan struct{})
	m.values = make(map[string]string)
	m.secrets = make(map[string]string)
	m.renderLanguage()
	if h := c.Host(); h != nil {
		m.wake = h.RequestRender
	}
	if runtime.GOOS == "android" {
		m.replyEvents = androidReplies
		m.loadingDir = true
		m.hostPoll = host.Issue(host.KindFilesDir, "")
		m.node("theme-toggle").SetAttribute("disabled", "")
		m.node("approval-trigger").SetAttribute("disabled", "")
		m.node("open-language").SetAttribute("disabled", "")
	} else {
		m.loadActiveSecret()
		if runtime.GOOS == "ios" {
			m.startupPluginsPending = true
		} else {
			m.startSavedPlugins()
		}
	}

	m.refreshImageProvider()

	m.renderAttachments()
	m.renderSettings()
	m.renderTheme()
	m.renderToolApprovalMode()
	if mobileHost() {
		mobileChat = m
	}
	return nil
}

func (m *Mod) Destroy(*module.Context) error {
	if mobileHost() && mobileChat == m {
		mobileChat = nil
	}
	m.replyMu.Lock()
	defer m.replyMu.Unlock()
	m.endBackground()
	m.workspace.cancelPress()
	m.clearWorkspaceTiles()
	m.closeWorkspaceWebView()
	if closer, ok := m.webBackend.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
	host.SetWorkspaceBackEnabled(false)
	host.SetReplyWorking(false)
	m.stopImageGesture()
	m.clearSelection()
	close(m.closed)
	m.images.clearThumbnails()
	for _, texture := range m.images.emoji {
		texture.Dispose()
	}
	for _, texture := range m.images.logos {
		if texture != nil {
			texture.Dispose()
		}
	}
	if m.providerDraft.cancel != nil {
		m.providerDraft.cancel()
	}
	if m.pluginDownload != nil {
		m.pluginDownload()
	}
	if m.updates.cancel != nil {
		m.updates.cancel()
	}
	for key := range m.pluginDiscoveries {
		m.stopPluginDiscovery(key)
	}
	for _, c := range m.chats {
		if c.cancel != nil {
			c.cancel()
		}
	}
	return nil
}

// Update drains background results and native bridge replies on the Onix
// thread. Background delivery never touches the UI.
func (m *Mod) Update(*module.Context, module.Tick) error {
	m.replyMu.Lock()
	defer m.replyMu.Unlock()
	if m.background.Load() != nil {
		return nil
	}
	if m.startupPluginsPending && host.HasEnteredForeground() {
		m.startupPluginsPending = false
		m.startSavedPlugins()
	}
	m.drainResults()
	m.pollHost()
	if mobileHost() {
		if host.TakeWorkspaceBack() && m.workspace.handlesBack() {
			m.workspaceBack()
		}
		m.openRequestedReply()
		if runtime.GOOS == "ios" && !m.noticesAsked && m.hostPoll == 0 && m.active.cancel != nil {
			m.noticesAsked = true
			m.hostPoll = host.Issue(host.KindNotificationPermission, "")
		}
	}
	if m.updates.startupPending && !m.loadingDir && !m.startupPluginsPending {
		m.checkUpdate()
	}
	m.showUpdatePromptIfReady()
	m.refreshHistoryDate()
	m.refreshWorkspace()
	if runtime.GOOS == "android" {
		host.SetWorkspaceBackEnabled(m.workspace.handlesBack())
	}
	m.updateSelection()
	return m.syncTranscriptScroll()
}

func (m *Mod) drainResults() {
	for {
		select {
		case result := <-m.results:
			m.flushReplies()
			m.applyResult(result)
		default:
			m.flushReplies()
			return
		}
	}
}

func (m *Mod) submit(result workerResult) {
	if result.chat != nil {
		m.deliverReply(result)
	} else {
		select {
		case m.results <- result:
		case <-m.closed:
			return
		}
	}
	if m.wake != nil && m.background.Load() == nil {
		m.wake()
	}
}

func (m *Mod) pollHost() {
	if m.hostPoll == 0 {
		return
	}
	result, ok := host.Reply(m.hostPoll)
	if !ok {
		return
	}
	m.hostPoll = 0
	if m.loadingDir {
		m.loadingDir = false
		if result.Err == nil && filepath.IsAbs(result.Text) {
			m.store.path = settingsPath(result.Text)
			if _, err := os.Stat(m.store.path); err == nil {
				m.settings = m.store.load()
				m.blank.project = m.settings.ActiveProject
				m.renderProjectTitle()
			}
			m.renderLanguage()
			m.renderHistory()
		} else {
			m.historyLoaded = true
			m.historyError(m.tr("history.directoryFailed"))
		}
		m.loadActiveSecret()
		m.startSecretRequest()
		m.startSavedPlugins()
		m.renderSettings()
		m.renderTheme()
		m.renderToolApprovalMode()
		m.node("theme-toggle").RemoveAttribute("disabled")
		m.node("approval-trigger").RemoveAttribute("disabled")
		m.node("open-language").RemoveAttribute("disabled")
		if m.drawerPage == drawerHistory {
			m.renderProjectHeader()
		}
		return
	}
	if done := m.hostDone; done != nil {
		m.hostDone = nil
		done(result)
	} else if m.updates.hostPending {
		m.updates.hostPending = false
		m.finishUpdate(result.Err)
	} else if request := m.hostSecret; request != nil {
		m.hostSecret = nil
		m.applySecretResult(*request, result)
	} else if done := m.clipboardDone; done != nil {
		m.clipboardDone = nil
		done(result.Err == nil)
	}
	m.startSecretRequest()
}

func (m *Mod) refreshImageProvider() {
	content := m.context.Content()
	if surface := content.Mut[htmlui.Surface](content.Root()); surface != nil {
		// Replacing Images makes retained HTML resolve sources that were still decoding.
		surface.Images = &htmlui.Images{Provider: m.images}
	}
}

// --- events ---------------------------------------------------------------

func (m *Mod) OnMessage(_ *module.Context, msg module.Message) error {
	if m.background.Load() != nil || msg.Topic != module.InputTopic {
		return nil
	}
	event, ok := msg.Value[module.Input]()
	if !ok {
		return module.ErrType
	}
	m.replyMu.Lock()
	defer m.replyMu.Unlock()
	m.flushReplies()
	m.handle(event)
	return nil
}

func (m *Mod) handle(event module.Input) {
	// Keep the scrim in place and ignore repeat taps until the exit finishes.
	if m.closing != nil && event.HTMLKind != htmlui.EventInput && event.HTMLKind != htmlui.EventChange {
		return
	}
	if m.updates.promptOpen {
		switch {
		case event.HTMLKind == htmlui.EventClick:
			switch event.HTMLID {
			case "update-later", "update-scrim":
				m.dismissUpdatePrompt(false)
			case "update-now":
				m.dismissUpdatePrompt(true)
			}
		case event.Event.Kind == scene.InputEventKeyDown && event.Event.Key == input.KeyEscape:
			m.dismissUpdatePrompt(false)
		}
		return
	}
	switch event.HTMLKind {
	case htmlui.EventClick:
		m.onClick(event.HTMLID)
	case htmlui.EventChange:
		m.changeProviderInput(event.HTMLID, event.Value)
	case htmlui.EventSubmit:
		if event.HTMLID == "prompt" && m.drawerPage == drawerClosed && m.picker == pickerClosed {
			m.send()
		}
	case htmlui.EventInput:
		if event.HTMLID == "prompt" {
			m.active.draft = event.Value
			m.resizePrompt(event.Value)
			m.updateComposer()
		} else if event.HTMLID == "message-edit-input" && m.messageEditor != nil {
			m.messageEditor.value = event.Value
			m.renderMessageEditor(m.messageEditor)
		} else if event.HTMLID == "model-search" {
			if m.picker == pickerModels {
				m.renderModelList(event.Value)
			}
		} else if event.HTMLID == "ws-search" && m.drawerPage == drawerWorkspace {
			m.filterWorkspace(event.Value)
		} else if event.HTMLID == "history-search" {
			if m.drawerPage == drawerHistory {
				m.searchHistory(event.Value)
			}
		} else {
			m.changeProviderInput(event.HTMLID, event.Value)
		}
	}
	if event.HTMLKind != "" {
		return
	}
	if m.handleSelection(event) {
		return
	}
	if m.drawerPage == drawerWorkspace {
		m.handleWorkspacePress(event)
	}
	if m.drawerPage == drawerWorkspace && m.workspace.imageVisible() && m.handleImageInput(event.Event) {
		return
	}
	if m.drawerPage == drawerHistory && m.handleHistoryInput(event) {
		return
	}
	if m.drawerPage == drawerProviders {
		m.handleProviderSwipe(event)
	}
	if m.onDrawerDrag(event) {
		return
	}
	if m.drawerPage != drawerClosed {
		if event.Event.Kind == scene.InputEventKeyDown && event.Event.Key == input.KeyEscape {
			if m.drawerPage == drawerProjects {
				m.projectClick("project-back")
			} else if m.drawerPage == drawerWorkspace {
				m.workspaceBack()
			} else {
				m.dismissDrawer(false)
			}
		}
		return
	}
	if m.picker != pickerClosed {
		if event.Event.Kind == scene.InputEventKeyDown && event.Event.Key == input.KeyEscape {
			m.setPicker(pickerClosed)
		}
		return
	}
	if m.activateChatTarget(event) {
		return
	}
	if event.Event.Kind == scene.InputEventKeyDown && event.Event.Key == input.KeyEscape && m.messageEditor != nil {
		m.closeMessageEditor()
		return
	}
	if event.Event.Kind == scene.InputEventKeyDown && event.Event.Key == input.KeyEnter {
		c := m.context.Content()
		if field, ok := c.HTMLControl(c.Root(), "prompt"); ok && field == c.FocusedControl() {
			if state, ok := c.Resource[*input.State](); ok && state.KeyModifiers(input.KeyEnter)&input.ModifierShift != 0 {
				return
			}
			m.send()
		}
	}
}

// --- drawer drag ----------------------------------------------------------
//
// Track travel toward the closing edge. Velocity is averaged over the gesture
// because the final sample often repeats the last move.

const (
	drawerGrabID      = "drawer-grab"
	drawerFlickSpeed  = 900  // px per second
	drawerFlickMin    = 24   // px travelled before a flick counts
	drawerCloseRatio  = 0.45 // fraction of the drawer's travel that closes it
	drawerSampleLimit = 8
)

type drawerSample struct {
	at     time.Time
	offset float32
}

func (m *Mod) onDrawerDrag(event module.Input) bool {
	if m.drawerPage == drawerClosed {
		m.dragging = false
		return false
	}
	position := event.Event.Y
	if m.sideDrawer() {
		position = -event.Event.X
	}
	offset := max(position-m.dragStart, 0)
	switch event.Event.Kind {
	case scene.InputEventPress:
		if !m.onGrabBar(event) {
			return false
		}
		m.dragging = true
		m.dragStart = position
		m.dragSamples = m.dragSamples[:0]
		m.dragSamples = append(m.dragSamples, drawerSample{time.Now(), 0})
		m.setDrawerOffset(0)
		return true
	case scene.InputEventMove:
		if !m.dragging {
			return false
		}
		m.appendDragSample(offset)
		m.setDrawerOffset(offset)
		return true
	case scene.InputEventRelease, scene.InputEventCancel:
		if !m.dragging {
			return false
		}
		m.dragging = false
		if event.Event.Kind == scene.InputEventRelease {
			m.appendDragSample(offset)
			flick := offset >= drawerFlickMin && m.dragVelocity() >= drawerFlickSpeed
			if flick || offset >= m.drawerTravel()*drawerCloseRatio {
				m.dismissDrawer(false)
				return true
			}
		}
		m.setDrawerOffset(0)
		return true
	}
	return false
}

// onGrabBar reports whether the press landed on the grab area. Pointer events
// that reach the module without an HTML id are routed from the module root, so
// the bounds check keeps a press elsewhere in the sheet from starting a drag.
func (m *Mod) onGrabBar(event module.Input) bool {
	if event.HTMLID == drawerGrabID {
		return true
	}
	if event.HTMLID != "" {
		return false
	}
	bounds, ok := m.node(drawerGrabID).Bounds()
	if !ok {
		return false
	}
	x, y := event.Event.X, event.Event.Y
	return x >= bounds.X && x <= bounds.X+bounds.Width && y >= bounds.Y && y <= bounds.Y+bounds.Height
}

func (m *Mod) appendDragSample(offset float32) {
	now := time.Now()
	if n := len(m.dragSamples); n > 0 && now.Sub(m.dragSamples[n-1].at) == 0 {
		return
	}
	m.dragSamples = append(m.dragSamples, drawerSample{now, offset})
	if len(m.dragSamples) > drawerSampleLimit {
		m.dragSamples = m.dragSamples[1:]
	}
}

// dragVelocity returns the closing speed in px per second over the samples
// collected during the gesture.
func (m *Mod) dragVelocity() float32 {
	if len(m.dragSamples) < 2 {
		return 0
	}
	first, last := m.dragSamples[0], m.dragSamples[len(m.dragSamples)-1]
	elapsed := last.at.Sub(first.at).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float32(float64(last.offset-first.offset) / elapsed)
}

func (m *Mod) drawerTravel() float32 {
	if bounds, ok := m.node("drawer").Bounds(); ok && bounds.Height > 0 {
		if m.sideDrawer() {
			return bounds.Width
		}
		return bounds.Height
	}
	return 1
}

// Move the drawer in layout so the grab control, scroll clip and contents
// share the same displacement and hit-test coordinates.
func (m *Mod) setDrawerOffset(offset float32) {
	drawer := m.node("drawer")
	if offset == 0 {
		drawer.RemoveAttribute("style")
		return
	}
	edge := "bottom"
	if m.sideDrawer() {
		edge = "left"
	}
	drawer.SetAttribute("style", edge+": "+strconv.FormatFloat(-float64(offset), 'f', -1, 32)+"px")
}

func (m *Mod) onClick(id string) {
	if m.openChatTarget(id) {
		return
	}
	if m.selection != nil {
		switch id {
		case "selection-copy":
			m.copySelection()
			return
		case "selection-all":
			m.selectAll()
			return
		}
		m.clearSelection()
	}
	if m.historySwipe.suppressClick(id) || m.providerSwipe.suppressClick(id) {
		return
	}
	if strings.HasPrefix(id, "project-") || id == "toolbar-project" {
		m.projectClick(id)
		return
	}
	if m.drawerPage == drawerWorkspace && strings.HasPrefix(id, "ws-") {
		if id == "ws-menu-scrim" && m.workspace.menuTrigger != "" {
			m.dismissDrawer(true)
			return
		}
		m.workspaceClick(id)
		return
	}
	switch id {
	case "open-workspace":
		if !m.loadingDir && m.drawerPage == drawerHistory {
			m.openWorkspace()
		}
	case "theme-toggle":
		if !m.loadingDir {
			m.settings.LightTheme = !m.settings.LightTheme
			m.renderTheme()
			if err := m.store.save(m.settings); err != nil {
				slog.Warn("save theme preference", "error", err)
			}
		}
	case "send":
		m.send()
	case "tool-allow", "tool-deny":
		m.resolveToolApproval(m.active, id == "tool-allow")
	case "retry-continue", "retry-end":
		m.resolveRetry(m.active, id == "retry-continue")
	case "stop":
		if m.active.cancel != nil {
			m.active.cancel()
		}
	case "open-history":
		m.setPanel(true)
	case "open-settings", "back-settings", "back-plugin-settings", "back-chat-settings", "back-language-settings", "back-about-settings":
		m.setDrawerPage(drawerSettings)
	case "open-chat-settings":
		if !m.loadingDir && m.drawerPage == drawerSettings {
			m.openChatSettings()
		}
	case "save-model-context":
		if m.drawerPage == drawerChatSettings {
			m.saveModelContext()
		}
	case "open-about":
		if m.drawerPage == drawerSettings {
			m.setDrawerPage(drawerAbout)
			m.renderAbout()
		}
	case "check-update":
		if m.drawerPage == drawerAbout {
			m.checkUpdate()
		}
	case "install-update":
		if m.drawerPage == drawerAbout {
			m.installUpdate()
		}
	case "open-language":
		if !m.loadingDir && m.drawerPage == drawerSettings {
			m.node("language-status").SetHidden(true)
			m.setDrawerPage(drawerLanguage)
		}
	case "language-zh-CN", "language-en":
		if m.drawerPage == drawerLanguage {
			m.setLanguage(uiLanguage(strings.TrimPrefix(id, "language-")))
		}
	case "back-history":
		m.setDrawerPage(drawerHistory)
	case "open-providers":
		m.setDrawerPage(drawerProviders)
		m.node("providers-status").SetText("")
	case "open-provider-form":
		if m.drawerPage == drawerProviders {
			m.openProviderFormAt(providerChannel{}, drawerProviders)
		}
	case "open-plugins":
		m.setDrawerPage(drawerPlugins)
	case "open-plugin-form":
		if m.drawerPage == drawerPlugins && !m.loadingDir {
			m.openPluginForm()
		}
	case "back-plugins":
		if m.drawerPage == drawerPluginForm {
			m.closePluginForm()
		}
	case "plugin-type-mcp", "plugin-type-package":
		if m.drawerPage == drawerPluginForm {
			m.selectPluginType(id == "plugin-type-package")
		}
	case "save-plugin":
		if m.drawerPage == drawerPluginForm {
			m.savePluginForm()
		}
	case "new-chat":
		m.openChat(m.blank)
	case "settings-scrim":
		m.dismissDrawer(true)
	case "attach":
		if m.settings.activeProvider().imageMode() {
			m.pick(true)
		} else {
			m.setAttachMenu(true)
		}
	case "image-mode":
		m.toggleImageMode()
	case "attach-scrim":
		m.exitOverlay("attach-sheet", id, func() { m.setAttachMenu(false) })
	case "attach-image":
		m.setAttachMenu(false)
		m.pick(true)
	case "attach-file":
		m.setAttachMenu(false)
		m.pick(false)
	case "approval-trigger":
		if m.picker == pickerToolApproval {
			m.setPicker(pickerClosed)
		} else {
			m.setPicker(pickerToolApproval)
		}
	case "approval-scrim":
		m.exitOverlay("approval-menu", id, func() { m.setPicker(pickerClosed) })
	case "approval-ask", "approval-allow-all":
		m.setToolApprovalMode(id == "approval-allow-all")
		m.setPicker(pickerClosed)
	case "model-trigger":
		m.setPicker(pickerModels)
	case "model-close", "model-scrim":
		m.exitOverlay("model-dialog", "model-scrim", func() { m.setPicker(pickerClosed) })
	case "pick-model-custom":
		if m.picker == pickerModels && !m.loadingDir {
			m.openProviderForm(providerChannel{})
		}
	case "fetch-models":
		if m.drawerPage == drawerProviderForm {
			m.fetchProviderModels()
		}
	case "save-provider":
		if m.drawerPage == drawerProviderForm {
			m.saveProvider()
		}
	case "cancel-provider":
		if m.drawerPage == drawerProviderForm {
			m.closeProviderForm()
		}
	case "protocol-openai", "protocol-claude", "protocol-gemini":
		protocol := providerProtocol(strings.TrimPrefix(id, "protocol-"))
		if protocol != protocolOpenAI || m.providerDraft.channel.Protocol != protocolOpenAIResponses {
			m.selectProviderProtocol(protocol)
		}
	case "provider-response":
		switch m.providerDraft.channel.Protocol {
		case protocolOpenAI:
			m.selectProviderProtocol(protocolOpenAIResponses)
		case protocolOpenAIResponses:
			m.selectProviderProtocol(protocolOpenAI)
		}
	default:
		if m.drawerPage == drawerClosed && m.picker == pickerClosed && m.handleMessageClick(id) {
			return
		}
		if v := m.reasoningViews[id]; v != nil && m.drawerPage == drawerClosed && m.picker == pickerClosed {
			v.expanded = !v.expanded
			m.renderReasoningContent(v)
		} else if v := m.toolViews[id]; v != nil && m.drawerPage == drawerClosed && m.picker == pickerClosed {
			v.expanded = !v.expanded
			m.renderToolOutput(v)
		} else if group := m.toolGroups[id]; group != nil && m.drawerPage == drawerClosed && m.picker == pickerClosed {
			group.expanded = !group.expanded
			group.toggle.SetAttribute("aria-expanded", strconv.FormatBool(group.expanded))
			group.content.SetHidden(!group.expanded)
		} else if size, ok := strings.CutPrefix(id, "chat-font-"); ok && m.drawerPage == drawerChatSettings {
			m.setChatFontSize(size)
		} else if model, ok := strings.CutPrefix(id, "pick-model-"); ok && m.picker == pickerModels {
			m.chooseModel(model)
		} else if effort, ok := strings.CutPrefix(id, "model-effort-"); ok && m.picker == pickerModelEffort {
			m.chooseEffort(effort)
		} else if providerID, ok := strings.CutPrefix(id, "provider-toggle-"); ok && m.drawerPage == drawerProviders {
			m.toggleProvider(providerID)
		} else if providerID, ok := strings.CutPrefix(id, "provider-edit-"); ok && m.drawerPage == drawerProviders {
			if channel, ok := m.savedProvider(providerID); ok {
				m.openProviderForm(channel)
			}
		} else if providerID, ok := strings.CutPrefix(id, "provider-delete-"); ok && m.drawerPage == drawerProviders && providerID == m.providerSwipe.openID {
			m.deleteProvider(providerID)
		} else if chatID, ok := strings.CutPrefix(id, "history-delete-"); ok && m.drawerPage == drawerHistory && chatID == m.historySwipe.openID {
			m.deleteChat(chatID)
		} else if chatID, ok := strings.CutPrefix(id, "chat-"); ok && m.drawerPage == drawerHistory {
			if chatID == m.historySwipe.openID {
				m.resetHistorySwipe()
			} else {
				m.openHistoryChat(chatID)
			}
		} else if strings.HasPrefix(id, "remove-") {
			m.removeAttachment(strings.TrimPrefix(id, "remove-"))
		} else if m.drawerPage == drawerPlugins && !m.loadingDir {
			if key, ok := strings.CutPrefix(id, "plugin-toggle-"); ok {
				m.togglePlugin(key)
			} else if key, ok := strings.CutPrefix(id, "plugin-delete-"); ok {
				m.deletePlugin(key)
			} else if key, ok := strings.CutPrefix(id, "plugin-refresh-"); ok {
				m.refreshPlugin(key)
			}
		}
	}
}

func (m *Mod) renderTheme() {
	theme, icon, settingsIconName, label := "dark", "sun", "settings", m.tr("theme.light")
	if m.settings.LightTheme {
		theme, icon, settingsIconName, label = "light", "moon", "settings-light", m.tr("theme.dark")
	}
	m.node("app").SetAttribute("data-theme", theme)
	host.SetLightTheme(m.settings.LightTheme)
	m.node("theme-icon").SetAttribute("src", iconPrefix+icon)
	m.node("settings-icon").SetAttribute("src", iconPrefix+settingsIconName)
	for _, name := range []string{"project-down", "ws-folder", "ws-import"} {
		source := iconPrefix + name
		if m.settings.LightTheme {
			source += "-light"
		}
		m.node(name+"-icon").SetAttribute("src", source)
	}
	m.renderImageModeIcons(m.settings.activeProvider().imageMode())
	button := m.node("theme-toggle")
	button.SetAttribute("aria-label", label)
	button.SetAttribute("title", label)
}

func (m *Mod) openHistoryChat(id string) {
	for _, chat := range m.chats {
		if chat.id == id && chat.project == m.settings.ActiveProject {
			m.openChat(chat)
			break
		}
	}
}

type drawerPage int

const (
	drawerClosed drawerPage = iota
	drawerHistory
	drawerWorkspace
	drawerProjects
	drawerSettings
	drawerProviders
	drawerProviderForm
	drawerPlugins
	drawerPluginForm
	drawerChatSettings
	drawerLanguage
	drawerAbout
)

func (m *Mod) setPanel(open bool) {
	if open {
		m.setDrawerPage(drawerHistory)
	} else {
		m.setDrawerPage(drawerClosed)
	}
}

func (m *Mod) dismissDrawer(animate bool) {
	panel, scrim := "drawer", "settings-scrim"
	finish := func() { m.setDrawerPage(drawerClosed) }
	// Forms that return to another page in the same drawer only fade the page.
	switch m.drawerPage {
	case drawerWorkspace:
		m.setDrawerOffset(0)
		switch {
		case m.workspace.busy:
			return
		case m.workspace.marked != nil && m.workspace.form == "":
			m.clearWorkspaceSelection()
			return
		case m.workspace.menuTrigger != "":
			panel, scrim, finish = "ws-menu", "", m.closeWorkspaceMenu
		case m.workspace.form != "":
			panel, scrim, finish = "workspace-page", "", m.workspaceBack
		}
	case drawerProviderForm:
		if m.providerDraft.saving {
			m.setDrawerOffset(0)
			return
		}
		if m.providerDraft.returnPage == drawerProviders {
			panel, scrim = "provider-form", ""
		}
		finish = m.closeProviderForm
	case drawerPluginForm:
		panel, scrim, finish = "plugin-form", "", m.closePluginForm
	}
	if animate {
		m.exitOverlay(panel, scrim, finish)
	} else {
		finish()
	}
}

func (m *Mod) setDrawerPage(page drawerPage) {
	m.cancelOverlayExit()
	// A second file link can replace a preview in the same drawer.
	if m.drawerPage == drawerWorkspace && m.workspace != nil {
		m.clearWorkspacePreview()
		m.closeWorkspaceMenu()
		m.clearWorkspaceTiles()
		m.node("ws-list").Clear()
		m.workspace = nil
	}
	if m.drawerPage == drawerProviders && page != drawerProviders {
		m.resetProviderSwipe()
	}
	if m.drawerPage == drawerHistory && page != drawerHistory {
		m.resetHistorySwipe()
		m.clearHistoryRows()
	}
	if m.drawerPage == drawerProjects && page != drawerProjects {
		m.projects.form = false
		m.projects.moving = nil
		m.projects.copying = nil
		m.node("project-list").Clear()
	}
	m.drawerPage = page
	m.dragging = false
	m.dragSamples = m.dragSamples[:0]
	m.setDrawerOffset(0)
	if page != drawerClosed {
		m.setPicker(pickerClosed)
		m.setAttachMenu(false)
	}
	m.node("panel").SetHidden(page == drawerClosed)
	m.node("history-head").SetHidden(page != drawerHistory)
	m.node("project-page").SetHidden(page != drawerProjects)
	if page == drawerHistory {
		m.node("drawer").SetAttribute("class", "history-drawer")
	} else {
		m.node("drawer").RemoveAttribute("class")
	}
	m.node("workspace-page").SetHidden(page != drawerWorkspace)
	m.node("history-page").SetHidden(page != drawerHistory)
	m.node("drawer-scroll").SetHidden(page != drawerSettings)
	m.node("providers-page").SetHidden(page != drawerProviders)
	m.node("provider-form").SetHidden(page != drawerProviderForm)
	m.node("plugins-page").SetHidden(page != drawerPlugins)
	m.node("plugin-form").SetHidden(page != drawerPluginForm)
	m.node("chat-settings-page").SetHidden(page != drawerChatSettings)
	m.node("language-page").SetHidden(page != drawerLanguage)
	m.node("about-page").SetHidden(page != drawerAbout)
	m.renderDrawerLabel()
	if page == drawerHistory {
		m.renderProjectHeader()
		m.renderHistory()
	}
}

func (m *Mod) renderDrawerLabel() {
	var key string
	switch m.drawerPage {
	case drawerClosed, drawerHistory:
		key = "history.title"
	case drawerProjects:
		key = "project.manage"
	case drawerWorkspace:
		key = "workspace.title"
	case drawerSettings:
		key = "settings.title"
	case drawerProviders:
		key = "providers.title"
	case drawerProviderForm:
		key = "providers.config"
	case drawerPlugins:
		key = "plugins.title"
	case drawerPluginForm:
		key = "plugins.add"
	case drawerChatSettings:
		key = "chat.title"
	case drawerLanguage:
		key = "language.title"
	case drawerAbout:
		key = "about.title"
	}
	m.node("drawer").SetAttribute("aria-label", m.tr(key))
	grabLabel := "drawer.drag"
	if m.sideDrawer() {
		grabLabel = "drawer.dragLeft"
	}
	m.node(drawerGrabID).SetAttribute("aria-label", m.tr(grabLabel))
}

// setAttachMenu shows or hides the popup anchored to the + button. The scrim
// covers the whole window, so a click anywhere outside the popup closes it.
func (m *Mod) setAttachMenu(open bool) {
	m.attachOpen = open
	if open {
		m.setPicker(pickerClosed)
	}
	m.node("attach-sheet").SetHidden(!open)
	m.node("attach-scrim").SetHidden(!open)
}

func (m *Mod) updateComposer() {
	busy := m.active.cancel != nil
	a := m.active.approval
	m.node("tool-approval").SetHidden(a == nil)
	if a != nil {
		m.node("tool-detail").SetText(a.detail)
	}
	r := m.active.retry
	m.node("retry-confirmation").SetHidden(r == nil)
	if r != nil {
		m.node("retry-detail").SetText(m.settings.Language.errorText(r.err))
	}
	m.node("send").SetHidden(busy || strings.TrimSpace(m.active.draft) == "" && len(m.active.pending) == 0)
	m.node("stop").SetHidden(!busy)
}

// --- DOM helpers ----------------------------------------------------------

func (m *Mod) node(id string) module.HTMLNode {
	node, _ := m.document.FindByID(id)
	return node
}

func (m *Mod) setProviderStatus(text string) {
	status := m.node("provider-status")
	status.SetText(text)
	status.SetHidden(text == "")
}

func (m *Mod) setPluginStatus(id, text string) {
	status := m.node(id)
	status.SetText(text)
	status.SetHidden(text == "")
}

func (m *Mod) appendSystem(text string) {
	m.appendMessage(message{Role: "system", Text: text}, -1, false)
}
