package server

import (
	"bogoma/internal/obs"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"time"

	"bogoma/internal/protocol"
	"bogoma/internal/world"
)

// Menu IDs are opaque to the client: it echoes them back in 0x09/0x10 so we
// know which menu a selection came from. For the quest menu the low two bytes
// have meaning to the client (episode, icon), so those IDs keep them zero.
const (
	MenuShip          = 0x11000001
	MenuBlock         = 0x11000002
	MenuGame          = 0x11000003
	MenuLobby         = 0x11000004
	MenuQuestCategory = 0x00110000
	MenuQuest         = 0x00120000
)

// Session is one TCP connection (login gate or ship).
type Session struct {
	srv    *Server
	conn   *protocol.Conn
	kind   Kind
	ship   int
	player *world.Player

	sentLobbyList bool
	questList     []string // quest IDs offered in the current quest menu
	categories    []string
}

func newSession(s *Server, c net.Conn, kind Kind, ship int) *Session {
	sess := &Session{srv: s, conn: protocol.NewConn(c), kind: kind, ship: ship}
	sess.player = s.World.AddPlayer(c.RemoteAddr().String(), sess)
	s.World.SetTrace(sess.player, startTrace(c.RemoteAddr(), kind, ship, sess.player.SessionID))
	if kind == KindShip {
		// Known from the port alone, before the client says anything; the
		// packet inspector uses it to place the connection on its ship.
		s.World.SetStage(sess.player, "ship", ship, 0)
	}
	id := sess.player.SessionID
	sess.conn.Hook = func(dir protocol.Direction, p protocol.Packet, from int) {
		s.World.RecordPacket(sess.player, dir, p, from)
		if s.Verbose {
			log.Printf("[s%d] %s %02X %-16s flag=%02X size=%#x", id, dir, p.Command, protocol.CommandName(p.Command), p.Flag, len(p.Payload)+4)
		}
	}
	return sess
}

// Send implements world.Sender.
func (s *Session) Send(cmd, flag byte, payload []byte) error {
	return s.conn.WritePacket(cmd, flag, payload)
}

// SendFrom implements world.RelaySender: it sends data forwarded from
// session from, which the packet inspector shows as coming from that client.
func (s *Session) SendFrom(from int, cmd, flag byte, payload []byte) error {
	return s.conn.WritePacketFrom(from, cmd, flag, payload)
}

func (s *Session) send(cmd, flag byte, payload []byte) {
	if err := s.Send(cmd, flag, payload); err != nil {
		s.conn.Close()
	}
}

func (s *Session) name() string { return fmt.Sprintf("s%d(%s)", s.player.SessionID, s.player.Name()) }

func (s *Session) run() {
	defer s.cleanup()
	cfg := s.srv.Config.Get()
	serverKey, clientKey := randomKey(), randomKey()

	// Step 1: the unencrypted welcome. 0x17 at the login gate, 0x02 elsewhere.
	cmd, copyright := byte(protocol.CmdWelcome), protocol.CopyrightLogin
	if s.kind == KindShip {
		cmd, copyright = protocol.CmdStartCrypt, protocol.CopyrightLobby
		if s.ship >= len(cfg.Ships) {
			s.srv.logf("%s connected to unconfigured ship port %d", s.name(), s.ship+1)
		}
	}
	if err := s.Send(cmd, 0, protocol.Welcome(copyright, serverKey, clientKey)); err != nil {
		return
	}
	// Step 2: everything after the welcome is encrypted in both directions.
	s.conn.EnableEncryption(serverKey, clientKey)
	s.srv.logf("%s connected to %s (server key %08X, client key %08X)", s.name(), s.where(), serverKey, clientKey)

	for {
		s.conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		p, err := s.conn.ReadPacket()
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.srv.logf("%s read error: %v", s.name(), err)
			}
			return
		}
		if err := s.dispatch(p); err != nil {
			s.srv.World.Span(s.player).Event("error", obs.A("message", err.Error()), obs.A("command", fmt.Sprintf("%02X", p.Command)))
			s.srv.logf("%s: %v", s.name(), err)
		}
	}
}

func (s *Session) where() string {
	if s.kind == KindLogin {
		return "login gate"
	}
	return fmt.Sprintf("ship %d", s.ship+1)
}

func (s *Session) cleanup() {
	res := s.srv.World.RemovePlayer(s.player)
	s.notifyLeave(res)
	s.conn.Close()
	s.srv.logf("%s disconnected", s.name())
}

// dispatch routes one decrypted packet to its handler.
func (s *Session) dispatch(p protocol.Packet) error {
	switch p.Command {
	// --- available everywhere -----------------------------------------------
	case protocol.CmdPing:
		s.srv.World.PingAnswered(s.player)
	case protocol.CmdTimeAccepted, protocol.CmdDisconnect, protocol.CmdQuestCancel,
		protocol.CmdDoneLoading, protocol.CmdArrowUpdate, protocol.CmdSimpleMail, protocol.CmdGuildSearch,
		protocol.CmdChoiceSearch, 0x89, 0xC2, 0xC3:
		return nil
	case protocol.CmdServerTime:
		s.send(protocol.CmdServerTime, 0, protocol.ServerTime(time.Now()))
	case protocol.CmdSaveInfo:
		// The client tells us its save counter; reply "OK to save" (flag 1).
		s.send(protocol.CmdEnableSave, 1, nil)
	case protocol.CmdLoginCheck:
		return s.onLoginCheck(p)
	case protocol.CmdRegister:
		s.send(protocol.CmdRegister, 1, nil) // registration always succeeds
	case protocol.CmdLogin, protocol.CmdLoginV1:
		return s.onLogin(p)
	case protocol.CmdShipList:
		s.sendShipMenu()
	case protocol.CmdMenuInfo:
		return s.onMenuInfo(p)
	case protocol.CmdMenuSelect:
		return s.onMenuSelect(p)

	// --- ship only ----------------------------------------------------------
	case protocol.CmdPlayerData, protocol.CmdLeaveGameReq:
		return s.onPlayerData(p)
	case protocol.CmdBlockList:
		s.sendBlockMenu()
	case protocol.CmdChangeLobby:
		sel := protocol.ParseMenuSelection(p.Flag, p.Payload)
		return s.joinLobby(int(sel.ItemID))
	case protocol.CmdChat:
		return s.onChat(p)
	case protocol.CmdGameCommand, protocol.CmdLargeBcast:
		s.onBroadcast(p)
	case protocol.CmdTargetCommand, protocol.CmdLargeTarget:
		s.onTarget(p)
	case protocol.CmdGameList:
		s.sendGameList()
	case protocol.CmdCreateGame:
		return s.onCreateGame(p)
	case protocol.CmdLobbyName:
		name := "LOBBY"
		if r := s.player.Room(); r != nil {
			name = r.Name
		}
		s.send(protocol.CmdLobbyName, 0, protocol.BareText(name))
	case protocol.CmdQuestMenu:
		s.sendQuestCategories()
	default:
		return fmt.Errorf("unhandled command %02X (%s), %d bytes", p.Command, protocol.CommandName(p.Command), len(p.Payload))
	}
	return nil
}

// ---------------------------------------------------------------------------
// Login

// onLoginCheck handles 9A, the first thing a DCv2 client sends: its serial
// number and access key. We accept everyone (this is a local, educational
// server) and answer "license OK, save it" so the client proceeds with 9D.
func (s *Session) onLoginCheck(p protocol.Packet) error {
	lc := protocol.ParseLoginCheck(p.Payload)
	s.srv.logf("%s license check: serial=%q access_key=%q hw=%q", s.name(), lc.Serial, mask(lc.AccessKey), lc.HardwareID)
	if !s.srv.Config.Get().AllowUnregistered && lc.Serial == "" {
		s.send(protocol.CmdLoginCheck, protocol.LoginBadSerialNumber, nil)
		obs.Logins.Inc("rejected")
		s.srv.World.Span(s.player).Fail("login rejected: empty serial")
		return errors.New("rejected: empty serial and unregistered users disabled")
	}
	// 9A has no guild card field and no character name; the number is
	// assigned at 9D.
	s.send(protocol.CmdLoginCheck, protocol.LoginOKSave, nil)
	return nil
}

func mask(s string) string {
	if len(s) <= 4 {
		return strings.Repeat("*", len(s))
	}
	return s[:2] + strings.Repeat("*", len(s)-4) + s[len(s)-2:]
}

// onLogin handles 9D (DCv2) / 93 (DCv1).
func (s *Session) onLogin(p protocol.Packet) error {
	l := protocol.ParseLogin(p.Payload)
	gc, err := s.srv.World.AssignGuildCard(s.player, world.GuildCardIdentity{
		Serial: l.Serial, AccessKey: l.AccessKey, Hardware: l.HardwareID, Name: l.CharacterName})
	if err != nil {
		s.srv.logf("%s guild card registry: %v", s.name(), err)
	}
	if !world.UnsetGuildCard(l.GuildCard) && l.GuildCard != gc {
		s.srv.logf("%s client sent guild card %d; its identity's number is %d", s.name(), l.GuildCard, gc)
	}
	s.srv.logf("%s login: serial=%q gc=%d name=%q sub_version=%02X", s.name(), l.Serial, gc, l.CharacterName, l.SubVersion)
	// 04 assigns the guild card number; the client stores it and uses it in
	// every later login.
	s.send(protocol.CmdClientConfig, 0, protocol.ClientConfig(gc))
	s.send(protocol.CmdServerTime, 0, protocol.ServerTime(time.Now()))

	cfg := s.srv.Config.Get()
	if s.kind == KindLogin {
		obs.Logins.Inc("ok")
		s.srv.World.SetStage(s.player, "login", -1, 0)
		if cfg.Welcome.ShowBannerOnLogin && cfg.Welcome.Banner != "" {
			s.send(protocol.CmdLargeMessage, 0, protocol.BareText(cfg.Welcome.Banner))
		}
		s.sendShipMenu()
		return nil
	}
	// Ship: ask for the character (0x95 -> client replies 0x61).
	s.srv.World.SetStage(s.player, "ship", s.ship, 0)
	s.send(protocol.CmdRequestData, 0, nil)
	return nil
}

// sendShipMenu sends the 07 ship select menu built from the live config.
func (s *Session) sendShipMenu() {
	cfg := s.srv.Config.Get()
	var items []protocol.MenuItem
	for i, sh := range cfg.Ships {
		items = append(items, protocol.MenuItem{MenuID: MenuShip, ItemID: uint32(i), Name: sh.Name})
	}
	flag, payload := protocol.Menu(cfg.ServerName, MenuShip, items)
	s.send(protocol.CmdShipSelect, flag, payload)
}

func (s *Session) sendBlockMenu() {
	cfg := s.srv.Config.Get()
	if s.ship < 0 || s.ship >= len(cfg.Ships) {
		return
	}
	ship := cfg.Ships[s.ship]
	var items []protocol.MenuItem
	for i, b := range ship.Blocks {
		items = append(items, protocol.MenuItem{MenuID: MenuBlock, ItemID: uint32(i + 1), Name: b})
	}
	// The title entry's name becomes the ship name in the lobby HUD.
	flag, payload := protocol.Menu(ship.Name, MenuBlock, items)
	s.send(protocol.CmdShipSelect, flag, payload)
	s.srv.World.SetStage(s.player, "block", s.ship, 0)
}

func (s *Session) onMenuInfo(p protocol.Packet) error {
	sel := protocol.ParseMenuSelection(0, p.Payload)
	cfg := s.srv.Config.Get()
	switch sel.MenuID {
	case MenuShip:
		text := cfg.Welcome.ShipInfo
		if int(sel.ItemID) < len(cfg.Ships) {
			text = fmt.Sprintf("$C6%s$C7\n%s", cfg.Ships[sel.ItemID].Name, cfg.Welcome.ShipInfo)
		}
		s.send(protocol.CmdShipInfo, 0, protocol.HeaderText(0, text))
	case MenuBlock:
		s.send(protocol.CmdShipInfo, 0, protocol.HeaderText(0, fmt.Sprintf("Block %d", sel.ItemID)))
	case MenuGame:
		s.send(protocol.CmdShipInfo, 0, protocol.HeaderText(0, s.gameInfo(sel.ItemID)))
	case MenuQuest:
		if int(sel.ItemID) < len(s.questList) {
			if q, ok := s.srv.Quests.Get(s.questList[sel.ItemID]); ok {
				s.send(protocol.CmdQuestInfo, 0, protocol.BareText(q.Long))
			}
		}
	case MenuQuestCategory:
		s.send(protocol.CmdQuestInfo, 0, protocol.BareText("Choose a category."))
	}
	return nil
}

func (s *Session) onMenuSelect(p protocol.Packet) error {
	sel := protocol.ParseMenuSelection(p.Flag, p.Payload)
	switch sel.MenuID {
	case MenuShip:
		return s.selectShip(int(sel.ItemID))
	case MenuBlock:
		return s.selectBlock(int(sel.ItemID))
	case MenuGame:
		return s.joinGame(sel.ItemID, sel.Password)
	case MenuQuestCategory:
		s.sendQuestList(int(sel.ItemID))
	case MenuQuest:
		return s.startQuest(int(sel.ItemID))
	case MenuLobby:
		return s.joinLobby(int(sel.ItemID))
	default:
		return fmt.Errorf("selection from unknown menu %08X item %d", sel.MenuID, sel.ItemID)
	}
	return nil
}

// selectShip redirects the client to the chosen ship's port with 0x19. The
// client disconnects, reconnects there, and the handshake starts over with 0x02.
func (s *Session) selectShip(idx int) error {
	cfg := s.srv.Config.Get()
	if idx < 0 || idx >= len(cfg.Ships) {
		return fmt.Errorf("invalid ship %d", idx)
	}
	ip := s.srv.advertisedIP(s.conn.Conn)
	port := cfg.Network.ShipPort + idx
	s.srv.logf("%s -> redirect to %s (%s:%d)", s.name(), cfg.Ships[idx].Name, ip, port)
	s.send(protocol.CmdRedirect, 0, protocol.Redirect(ip, uint16(port)))
	return nil
}

func (s *Session) selectBlock(block int) error {
	cfg := s.srv.Config.Get()
	if s.ship < 0 || s.ship >= len(cfg.Ships) || block < 1 || block > len(cfg.Ships[s.ship].Blocks) {
		return fmt.Errorf("invalid block %d", block)
	}
	s.srv.World.SetStage(s.player, "lobby", -1, block)
	return s.joinLobbyInBlock(block, 0)
}

// ---------------------------------------------------------------------------
// Character data

// onPlayerData handles 61 (character data) and 98 (leaving a game, same format).
func (s *Session) onPlayerData(p protocol.Packet) error {
	c, err := protocol.ParseCharacter(p.Payload)
	if err != nil {
		return err
	}
	first := !s.player.HasChar
	s.srv.World.SetCharacter(s.player, c)
	s.srv.World.RegisterOwnCard(s.player)
	if first {
		s.srv.logf("%s character: %s Lv%d %s / %s, %d meseta, %d items", s.name(), c.Name, c.Level, c.ClassName(), c.SectionIDName(), c.Meseta, c.NumItems)
	}
	if p.Command == protocol.CmdLeaveGameReq {
		// Leaving a game: remove from the room now. The client sends 84 when it
		// is ready to be placed in a lobby.
		res := s.srv.World.LeaveRoom(s.player)
		s.notifyLeave(res)
		return nil
	}
	if first && s.player.Room() == nil {
		s.sendBlockMenu()
	}
	return nil
}

// startTrace begins a connection's span. A ship connection from the address
// that just used the login gate joins that trace, so a player's visit is one
// trace: login gate, then ship.
func startTrace(addr net.Addr, kind Kind, ship, session int) *obs.Span {
	host := addr.String()
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	key := "visit:" + host
	name := "login gate connection"
	var parent *obs.Span
	if kind == KindShip {
		name, parent = fmt.Sprintf("ship %d connection", ship+1), obs.Tracing.Take(key)
		obs.Connections.Inc("ship")
	} else {
		obs.Connections.Inc("login")
	}
	sp := obs.Tracing.Start(name, parent, obs.A("net.peer.address", host), obs.A("bogoma.session", session))
	if kind == KindLogin {
		obs.Tracing.Remember(key, sp, 2*time.Minute)
	}
	return sp
}
