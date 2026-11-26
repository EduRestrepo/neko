package session

import (
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/m1k1o/neko/server/pkg/types"
	"github.com/m1k1o/neko/server/pkg/types/event"
)

// client is expected to reconnect within 5 second
// if some unexpected websocket disconnect happens
const wsDelayedDuration = 5 * time.Second

type SessionCtx struct {
	id      string
	token   string
	logger  zerolog.Logger
	manager *SessionManagerCtx
	dataMu  sync.RWMutex
	profile types.MemberProfile
	state   types.SessionState

	websocketPeer types.WebSocketPeer
	websocketMu   sync.Mutex

	// websocket delayed set connected events
	wsDelayedMu    sync.Mutex
	wsDelayedTimer *time.Timer

	webrtcPeer types.WebRTCPeer
	webrtcMu   sync.Mutex
}

func (session *SessionCtx) ID() string {
	return session.id
}

func (session *SessionCtx) Profile() types.MemberProfile {
	session.dataMu.RLock()
	defer session.dataMu.RUnlock()

	return session.profile
}

func (session *SessionCtx) setProfile(profile types.MemberProfile) types.MemberProfile {
	session.dataMu.Lock()
	defer session.dataMu.Unlock()

	old := session.profile
	session.profile = profile
	return old
}

func (session *SessionCtx) profileChanged() {
	profile := session.Profile()
	if !profile.CanHost && session.IsHost() {
		session.ClearHost()
	}

	if !profile.CanConnect || !profile.CanLogin || !profile.CanWatch {
		// The peer may have been removed if the user disconnected while
		// waiting for the delayed teardown, or it may not have connected yet.
		if webrtcPeer := session.GetWebRTCPeer(); webrtcPeer != nil {
			webrtcPeer.Destroy()
		}
	}

	if (!profile.CanConnect || !profile.CanLogin) && session.State().IsConnected {
		session.DestroyWebSocketPeer("profile changed")
	}

	// update webrtc paused state
	if webrtcPeer := session.GetWebRTCPeer(); webrtcPeer != nil {
		webrtcPeer.SetPaused(session.PrivateModeEnabled())
	}
}

func (session *SessionCtx) State() types.SessionState {
	session.dataMu.RLock()
	defer session.dataMu.RUnlock()

	return session.state
}

func (session *SessionCtx) IsHost() bool {
	return session.manager.isHost(session)
}

func (session *SessionCtx) SetAsHost() {
	session.manager.setHost(session, session)
}

func (session *SessionCtx) SetAsHostBy(bySession types.Session) {
	session.manager.setHost(bySession, session)
}

func (session *SessionCtx) ClearHost() {
	session.manager.setHost(session, nil)
}

func (session *SessionCtx) PrivateModeEnabled() bool {
	return session.manager.Settings().PrivateMode && !session.Profile().IsAdmin
}

func (session *SessionCtx) SetCursor(cursor types.Cursor) {
	if session.manager.Settings().InactiveCursors && session.Profile().SendsInactiveCursor {
		session.manager.SetCursor(cursor, session)
	}
}

// ---
// websocket
// ---

// Connect WebSocket peer sets current peer and emits connected event. It also destroys the
// previous peer, if there was one. If the peer is already set, it will be ignored.
func (session *SessionCtx) ConnectWebSocketPeer(websocketPeer types.WebSocketPeer) {
	session.websocketMu.Lock()
	isCurrentPeer := websocketPeer == session.websocketPeer
	session.websocketPeer, websocketPeer = websocketPeer, session.websocketPeer
	session.websocketMu.Unlock()

	// ignore if already set
	if isCurrentPeer {
		return
	}

	session.logger.Info().Msg("set websocket connected")

	// a session replacing its peer is already counted, and disconnecting
	// the replaced peer is ignored because it is no longer the current one
	now := time.Now()
	session.dataMu.Lock()
	wasConnected := session.state.IsConnected
	isAdmin := session.profile.IsAdmin
	session.state.IsConnected = true
	session.state.ConnectedSince = &now
	session.state.NotConnectedSince = nil
	session.dataMu.Unlock()

	if !wasConnected {
		session.manager.statsConnected(isAdmin)
	}

	session.manager.emmiter.Emit("connected", session)

	// if there is a previous peer, destroy it
	if websocketPeer != nil {
		websocketPeer.Destroy("connection replaced")
	}
}

// Disconnect WebSocket peer sets current peer to nil and emits disconnected event. It also
// allows for a delayed disconnect. That means, the peer will not be disconnected immediately,
// but after a delay. If the peer is connected again before the delay, the disconnect will be
// cancelled.
//
// If the peer is not the current peer or the peer is nil, it will be ignored.
func (session *SessionCtx) DisconnectWebSocketPeer(websocketPeer types.WebSocketPeer, delayed bool) {
	if delayed {
		session.websocketMu.Lock()
		isCurrentPeer := websocketPeer == session.websocketPeer && websocketPeer != nil
		session.websocketMu.Unlock()

		if !isCurrentPeer {
			return
		}

		wsDelayedTimer := time.AfterFunc(wsDelayedDuration, func() {
			session.DisconnectWebSocketPeer(websocketPeer, false)
		})

		session.wsDelayedMu.Lock()
		if session.wsDelayedTimer != nil {
			session.wsDelayedTimer.Stop()
		}
		session.wsDelayedTimer = wsDelayedTimer
		session.wsDelayedMu.Unlock()

		session.logger.Info().Msg("delayed websocket disconnected")
		return
	}

	// Atomically claim and clear the current peer so concurrent disconnects
	// (e.g., delayed timer + DestroyWebSocketPeer) cannot double-disconnect.
	session.websocketMu.Lock()
	isCurrentPeer := websocketPeer == session.websocketPeer && websocketPeer != nil
	if isCurrentPeer {
		session.websocketPeer = nil
	}
	session.websocketMu.Unlock()

	if !isCurrentPeer {
		return
	}

	session.wsDelayedMu.Lock()
	if session.wsDelayedTimer != nil {
		session.wsDelayedTimer.Stop()
		session.wsDelayedTimer = nil
	}
	session.wsDelayedMu.Unlock()

	session.logger.Info().Msg("set websocket disconnected")

	now := time.Now()
	session.dataMu.Lock()
	session.state.IsConnected = false
	session.state.ConnectedSince = nil
	session.state.NotConnectedSince = &now
	isAdmin := session.profile.IsAdmin
	isWatching := session.state.IsWatching
	session.dataMu.Unlock()

	session.manager.statsDisconnected(isAdmin, now)

	session.manager.emmiter.Emit("disconnected", session)

	// A peer that never connected gets no ICE timeout and would keep its
	// capture subscriptions, while a connected one is closed by its own
	// connection state changes.
	if webrtcPeer := session.GetWebRTCPeer(); webrtcPeer != nil && !isWatching {
		webrtcPeer.Destroy()
	}
}

// Destroy WebSocket peer disconnects the peer and destroys it. It ensures that the peer is
// disconnected immediately even though normal flow would be to disconnect it delayed.
func (session *SessionCtx) DestroyWebSocketPeer(reason string) {
	session.websocketMu.Lock()
	peer := session.websocketPeer
	session.websocketMu.Unlock()

	if peer == nil {
		return
	}

	// disconnect peer first, so that it is not used anymore
	session.DisconnectWebSocketPeer(peer, false)

	// destroy it afterwards
	peer.Destroy(reason)
}

// Send event to websocket peer.
func (session *SessionCtx) Send(event string, payload any) {
	session.websocketMu.Lock()
	peer := session.websocketPeer
	session.websocketMu.Unlock()

	if peer != nil {
		peer.Send(event, payload)
	}
}

// ---
// webrtc
// ---

// Set webrtc peer and destroy the old one, if there is old one.
func (session *SessionCtx) SetWebRTCPeer(webrtcPeer types.WebRTCPeer) {
	session.webrtcMu.Lock()
	oldPeer := session.webrtcPeer
	session.webrtcPeer = webrtcPeer
	session.webrtcMu.Unlock()

	if oldPeer != nil && oldPeer != webrtcPeer {
		oldPeer.Destroy()
	}
}

// Set if current webrtc peer is connected or not. Since there might be lefover calls from
// webrtc peer, that are not used anymore, we need to check if the webrtc peer is still the
// same as the one we are setting the connected state for.
//
// If webrtc peer is disconnected, we don't expect it to be reconnected, so we set it to nil
// and send a signal close to the client. New connection is expected to use a new webrtc peer.
func (session *SessionCtx) SetWebRTCConnected(webrtcPeer types.WebRTCPeer, connected bool) {
	session.webrtcMu.Lock()
	isCurrentPeer := webrtcPeer == session.webrtcPeer
	session.webrtcMu.Unlock()

	if !isCurrentPeer {
		return
	}

	session.logger.Info().
		Bool("connected", connected).
		Msg("set webrtc connected")

	// update state
	now := time.Now()
	session.dataMu.Lock()
	session.state.IsWatching = connected
	if connected {
		session.state.WatchingSince = &now
		session.state.NotWatchingSince = nil
	} else {
		session.state.WatchingSince = nil
		session.state.NotWatchingSince = &now
	}
	session.dataMu.Unlock()

	session.manager.emmiter.Emit("state_changed", session)

	if connected {
		return
	}

	session.webrtcMu.Lock()
	isCurrentPeer = webrtcPeer == session.webrtcPeer
	if isCurrentPeer {
		session.webrtcPeer = nil
	}
	session.webrtcMu.Unlock()

	if isCurrentPeer {
		session.Send(event.SIGNAL_CLOSE, nil)
	}
}

// Get current WebRTC peer. Nil if not connected.
func (session *SessionCtx) GetWebRTCPeer() types.WebRTCPeer {
	session.webrtcMu.Lock()
	defer session.webrtcMu.Unlock()

	return session.webrtcPeer
}
