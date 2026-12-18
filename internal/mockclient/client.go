// Package mockclient is a headless PSO DC v2 client. It speaks the real
// handshake and packet formats, so it exercises the server exactly like a
// Dreamcast would (minus 3D graphics). It powers cmd/mockclient and the
// server's integration tests.
package mockclient

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"bogoma/internal/protocol"
	"bogoma/internal/prs"
	"bogoma/internal/quest"
)

// Client is one simulated Dreamcast.
type Client struct {
	Name      string
	Class     byte
	SectionID byte
	Level     uint32
	Serial    string
	AccessKey string
	Timeout   time.Duration
	// Logf receives a line per notable step (nil = silent).
	Logf func(format string, args ...any)

	GuildCard uint32
	ClientID  int
	// EnemyBase is added to the enemy numbers SimulateCombat hits. Enemy
	// numbers run across every floor, Pioneer 2's people first, so on a
	// server with disc data a base past them (20 on the US disc) hits real
	// Forest 1 enemies.
	EnemyBase int
	Floor     int // current floor: 15 in a lobby, 0 (Pioneer 2) on joining a game
	LeaderID  int
	ShipName  string
	ShipAddr  string
	Banner    string
	Lobby     []protocol.LobbyPlayer

	mu       sync.Mutex
	conn     *protocol.Conn
	inbox    chan protocol.Packet
	readErr  error
	Received []protocol.Packet // everything received (for assertions)
}

// New creates a client with sensible defaults.
func New(name string) *Client {
	return &Client{Name: name, Class: 0, SectionID: 6, Level: 10, Serial: "1A2B3C4D", AccessKey: "BOGOMAKEY123",
		Timeout: 5 * time.Second, GuildCard: 0xFFFFFFFF}
}

func (c *Client) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf("[%s] "+format, append([]any{c.Name}, args...)...)
	}
}

// connect dials addr and performs the welcome/encryption handshake. It
// expects 0x17 (login gate) or 0x02 (ship) as the first, unencrypted packet.
func (c *Client) connect(addr string, want byte) error {
	nc, err := net.DialTimeout("tcp4", addr, c.Timeout)
	if err != nil {
		return err
	}
	conn := protocol.NewConn(nc)
	conn.IsClient = true
	nc.SetReadDeadline(time.Now().Add(c.Timeout))
	p, err := conn.ReadPacket()
	if err != nil {
		nc.Close()
		return fmt.Errorf("reading welcome: %w", err)
	}
	if p.Command != want {
		nc.Close()
		return fmt.Errorf("expected welcome %02X, got %02X", want, p.Command)
	}
	copyright, serverKey, clientKey, err := protocol.ParseWelcome(p.Payload)
	if err != nil {
		nc.Close()
		return err
	}
	nc.SetReadDeadline(time.Time{})
	// The client encrypts with client_key and decrypts with server_key.
	conn.EnableEncryption(clientKey, serverKey)
	c.logf("connected to %s: %q server_key=%08X client_key=%08X", addr, copyright, serverKey, clientKey)

	c.mu.Lock()
	if c.conn != nil {
		c.conn.Close()
	}
	c.conn = conn
	c.inbox = make(chan protocol.Packet, 256)
	inbox := c.inbox
	c.mu.Unlock()
	go c.reader(conn, inbox)
	return nil
}

func (c *Client) reader(conn *protocol.Conn, inbox chan protocol.Packet) {
	defer close(inbox)
	for {
		p, err := conn.ReadPacket()
		if err != nil {
			c.mu.Lock()
			c.readErr = err
			c.mu.Unlock()
			return
		}
		if p.Command == protocol.CmdPing {
			conn.WritePacket(protocol.CmdPing, 0, nil)
			continue
		}
		c.mu.Lock()
		c.Received = append(c.Received, p)
		c.mu.Unlock()
		inbox <- p
	}
}

// Send writes one packet.
func (c *Client) Send(cmd, flag byte, payload []byte) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("not connected")
	}
	return conn.WritePacket(cmd, flag, payload)
}

// Expect waits for a packet with one of the given commands, discarding (but
// recording) others.
func (c *Client) Expect(cmds ...byte) (protocol.Packet, error) {
	c.mu.Lock()
	inbox := c.inbox
	c.mu.Unlock()
	deadline := time.After(c.Timeout)
	for {
		select {
		case p, ok := <-inbox:
			if !ok {
				return protocol.Packet{}, fmt.Errorf("connection closed while waiting for %X: %v", cmds, c.readErr)
			}
			for _, want := range cmds {
				if p.Command == want {
					return p, nil
				}
			}
			c.handleAsync(p)
		case <-deadline:
			return protocol.Packet{}, fmt.Errorf("timeout waiting for command(s) % X", cmds)
		}
	}
}

// handleAsync processes packets that can arrive at any time.
func (c *Client) handleAsync(p protocol.Packet) {
	switch p.Command {
	case protocol.CmdAddToLobby, protocol.CmdAddToGame:
		_, _, _, players := protocol.ParseJoinLobby(p.Payload)
		c.mu.Lock()
		c.Lobby = append(c.Lobby, players...)
		c.mu.Unlock()
		for _, pl := range players {
			c.logf("player joined: %s (client %d)", pl.Name, pl.ClientID)
		}
	case protocol.CmdChat:
		_, text := protocol.ParseHeaderText(p.Payload)
		c.logf("chat: %s", strings.Replace(protocol.StripColor(text), "\t", ": ", 1))
	case protocol.CmdLeaveLobby, protocol.CmdLeaveGame:
		c.logf("client %d left", p.Flag)
	}
}

// Drain processes whatever is queued without blocking.
func (c *Client) Drain(wait time.Duration) {
	c.mu.Lock()
	inbox := c.inbox
	c.mu.Unlock()
	t := time.After(wait)
	for {
		select {
		case p, ok := <-inbox:
			if !ok {
				return
			}
			c.handleAsync(p)
		case <-t:
			return
		}
	}
}

// Close disconnects.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.WritePacket(protocol.CmdDisconnect, 0, nil)
		c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) login() error {
	return c.Send(protocol.CmdLogin, 0, protocol.BuildLogin(protocol.Login{GuildCard: c.GuildCard, HardwareID: 0x0000DEADBEEF,
		SubVersion: 0x26, Language: 1, Serial: c.Serial, AccessKey: c.AccessKey, CharacterName: c.Name}))
}

// LoginGate performs the login-gate flow and returns the ship address from
// the 0x19 redirect:
//
//	S 17 welcome -> C 9A license -> S 9A ok -> C 9D login -> S 04 guild card,
//	S B1 time, S 1A banner, S 07 ship menu -> C 10 pick ship -> S 19 redirect
func (c *Client) LoginGate(addr string, ship int) (string, error) {
	if err := c.connect(addr, protocol.CmdWelcome); err != nil {
		return "", err
	}
	if err := c.Send(protocol.CmdLoginCheck, 0, protocol.BuildLoginCheck(protocol.LoginCheck{Serial: c.Serial, AccessKey: c.AccessKey,
		Hardware: 0x0000DEADBEEF, SubVersion: 0x26, HardwareID: "0000DEADBEEF"})); err != nil {
		return "", err
	}
	p, err := c.Expect(protocol.CmdLoginCheck)
	if err != nil {
		return "", err
	}
	if p.Flag != protocol.LoginOK && p.Flag != protocol.LoginOKSave {
		return "", fmt.Errorf("license rejected (code %02X)", p.Flag)
	}
	if err := c.login(); err != nil {
		return "", err
	}
	if p, err = c.Expect(protocol.CmdClientConfig); err != nil {
		return "", err
	}
	c.GuildCard = protocol.U32At(p.Payload, 4)
	c.logf("assigned guild card %d", c.GuildCard)
	p, err = c.Expect(protocol.CmdShipSelect, protocol.CmdLargeMessage)
	if err != nil {
		return "", err
	}
	if p.Command == protocol.CmdLargeMessage {
		c.Banner = protocol.StripColor(protocol.DecodeText(p.Payload))
		c.logf("banner: %q", c.Banner)
		if p, err = c.Expect(protocol.CmdShipSelect); err != nil {
			return "", err
		}
	}
	title, ships := protocol.ParseMenu(p.Flag, p.Payload)
	if ship >= len(ships) {
		return "", fmt.Errorf("ship %d not offered (menu %q has %d)", ship, title, len(ships))
	}
	c.ShipName = ships[ship].Name
	c.logf("ship menu %q: %d ship(s); choosing %q", title, len(ships), c.ShipName)
	c.Send(protocol.CmdMenuSelect, 0, protocol.BuildMenuSelection(ships[ship].MenuID, ships[ship].ItemID))
	if p, err = c.Expect(protocol.CmdRedirect); err != nil {
		return "", err
	}
	ip, port := protocol.ParseRedirect(p.Payload)
	c.ShipAddr = fmt.Sprintf("%s:%d", ip, port)
	c.logf("redirected to %s", c.ShipAddr)
	c.Close()
	return c.ShipAddr, nil
}

// EnterShip connects to a ship, sends character data, picks a block and
// waits for the lobby join:
//
//	S 02 -> C 9D -> S 04, B1, 95 -> C 61 character -> S 07 block menu ->
//	C 10 block -> S 83 lobby list, 67 join lobby
func (c *Client) EnterShip(addr string, block int) error {
	if err := c.connect(addr, protocol.CmdStartCrypt); err != nil {
		return err
	}
	if err := c.login(); err != nil {
		return err
	}
	if _, err := c.Expect(protocol.CmdRequestData); err != nil {
		return err
	}
	raw := protocol.NewCharacterRaw(c.Name, c.Class, c.SectionID, c.Level, 1000)
	payload := append(raw, make([]byte, 0x4F0-len(raw))...)
	c.Send(protocol.CmdPlayerData, 2, payload)
	p, err := c.Expect(protocol.CmdShipSelect)
	if err != nil {
		return err
	}
	title, blocks := protocol.ParseMenu(p.Flag, p.Payload)
	if block < 1 || block > len(blocks) {
		return fmt.Errorf("block %d not offered", block)
	}
	c.logf("block menu (ship %q): choosing %s", title, blocks[block-1].Name)
	c.Send(protocol.CmdMenuSelect, 0, protocol.BuildMenuSelection(blocks[block-1].MenuID, blocks[block-1].ItemID))
	return c.waitLobby()
}

func (c *Client) waitLobby() error {
	p, err := c.Expect(protocol.CmdJoinLobby)
	if err != nil {
		return err
	}
	cid, leader, lobby, players := protocol.ParseJoinLobby(p.Payload)
	c.mu.Lock()
	c.ClientID, c.LeaderID, c.Lobby = int(cid), int(leader), players
	c.mu.Unlock()
	c.Floor = 15
	c.logf("joined lobby %d as client %d with %d player(s)", lobby+1, cid, len(players))
	return nil
}

// Chat sends a chat line (the client sends just the text).
func (c *Client) Chat(msg string) error {
	return c.Send(protocol.CmdChat, 0, protocol.HeaderText(0, msg))
}

// Move broadcasts a 6x3F position update.
func (c *Client) Move(floor int16, x, y, z float32) error {
	return c.Send(protocol.CmdGameCommand, 0, protocol.BuildSetPosition(c.ClientID, floor, x, y, z))
}

// SendGuildCard sends this client's guild card to another client ID (6x06 via 62).
func (c *Client) SendGuildCard(target int, description string) error {
	sub := protocol.BuildGuildCardSub(protocol.GuildCard{GuildCard: c.GuildCard, Name: c.Name, Description: description,
		SectionID: c.SectionID, Class: c.Class})
	return c.Send(protocol.CmdTargetCommand, byte(target), sub)
}

// ChangeLobby uses the lobby teleporter (84).
func (c *Client) ChangeLobby(num int) error {
	c.Send(protocol.CmdChangeLobby, 0, protocol.BuildMenuSelection(0x11000004, uint32(num)))
	return c.waitLobby()
}

// CreateGame sends C1 and waits for 64.
func (c *Client) CreateGame(name string, difficulty byte) error {
	c.Send(protocol.CmdCreateGame, 0, protocol.BuildCreateGame(name, "", difficulty))
	return c.waitGame()
}

func (c *Client) waitGame() error {
	p, err := c.Expect(protocol.CmdJoinGame)
	if err != nil {
		return err
	}
	if len(p.Payload) < 0x10C {
		return fmt.Errorf("64 too short: %#x", len(p.Payload))
	}
	c.mu.Lock()
	c.ClientID, c.LeaderID = int(p.Payload[0x100]), int(p.Payload[0x101])
	c.mu.Unlock()
	c.Floor = 0
	c.logf("joined game as client %d (leader %d, %d players)", p.Payload[0x100], p.Payload[0x101], p.Flag)
	c.Send(protocol.CmdLobbyName, 0, nil)
	c.Send(protocol.CmdDoneLoading, 0, nil)
	return nil
}

// JoinGameByName requests the game list (08) and joins the named game.
func (c *Client) JoinGameByName(name string) error {
	c.Send(protocol.CmdGameList, 0, nil)
	p, err := c.Expect(protocol.CmdGameList)
	if err != nil {
		return err
	}
	_, games := protocol.ParseMenu(p.Flag, p.Payload)
	for _, g := range games {
		if g.Name == name {
			c.Send(protocol.CmdMenuSelect, 0, protocol.BuildMenuSelection(g.MenuID, g.ItemID))
			return c.waitGame()
		}
	}
	return fmt.Errorf("game %q not in list (%d games)", name, len(games))
}

// LeaveGame sends 98 then 84 and waits for the lobby.
func (c *Client) LeaveGame() error {
	raw := protocol.NewCharacterRaw(c.Name, c.Class, c.SectionID, c.Level, 1000)
	c.Send(protocol.CmdLeaveGameReq, 2, append(raw, make([]byte, 0x4F0-len(raw))...))
	return c.ChangeLobby(0)
}

// QuestDownload is what StartQuest received.
type QuestDownload struct {
	Name     string
	Files    map[string][]byte // filename -> PRS-compressed bytes
	Bin, Dat []byte            // decompressed
	Quest    *quest.Quest
}

// ListQuests opens the Hunter's Guild counter (A2) and returns category and
// quest names: map[category][]quest name.
func (c *Client) ListQuests() (map[string][]string, error) {
	out := map[string][]string{}
	c.Send(protocol.CmdQuestMenu, 0, nil)
	p, err := c.Expect(protocol.CmdQuestMenu, protocol.CmdMessageBox)
	if err != nil {
		return nil, err
	}
	if p.Command == protocol.CmdMessageBox {
		return out, nil
	}
	for _, cat := range protocol.ParseQuestMenu(p.Payload) {
		c.Send(protocol.CmdMenuSelect, 0, protocol.BuildMenuSelection(cat.MenuID, cat.ItemID))
		qp, err := c.Expect(protocol.CmdQuestMenu)
		if err != nil {
			return nil, err
		}
		for _, q := range protocol.ParseQuestMenu(qp.Payload) {
			out[cat.Name] = append(out[cat.Name], q.Name)
		}
		c.Send(protocol.CmdQuestMenu, 0, nil) // reopen to get back to categories
		if _, err := c.Expect(protocol.CmdQuestMenu); err != nil {
			return nil, err
		}
	}
	c.Send(protocol.CmdQuestCancel, 0, nil)
	return out, nil
}

// StartQuest opens the counter, picks quest `name` and downloads it.
func (c *Client) StartQuest(name string) (*QuestDownload, error) {
	c.Send(protocol.CmdQuestMenu, 0, nil)
	p, err := c.Expect(protocol.CmdQuestMenu)
	if err != nil {
		return nil, err
	}
	for _, cat := range protocol.ParseQuestMenu(p.Payload) {
		c.Send(protocol.CmdMenuSelect, 0, protocol.BuildMenuSelection(cat.MenuID, cat.ItemID))
		qp, err := c.Expect(protocol.CmdQuestMenu)
		if err != nil {
			return nil, err
		}
		for _, q := range protocol.ParseQuestMenu(qp.Payload) {
			if q.Name == name {
				c.Send(protocol.CmdMenuSelect, 0, protocol.BuildMenuSelection(q.MenuID, q.ItemID))
				return c.ReceiveQuest()
			}
		}
		c.Send(protocol.CmdQuestMenu, 0, nil)
		if _, err := c.Expect(protocol.CmdQuestMenu); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("quest %q not offered", name)
}

// ReceiveQuest collects 44/13 packets until both files are complete.
func (c *Client) ReceiveQuest() (*QuestDownload, error) {
	d := &QuestDownload{Files: map[string][]byte{}}
	sizes := map[string]int{}
	for len(sizes) < 2 || !complete(d.Files, sizes) {
		p, err := c.Expect(protocol.CmdOpenFile, protocol.CmdWriteFile)
		if err != nil {
			return nil, err
		}
		if p.Command == protocol.CmdOpenFile {
			fn, size := protocol.ParseOpenFile(p.Payload)
			sizes[fn] = size
			d.Name = protocol.StripColor(strings.TrimPrefix(protocol.TextAt(p.Payload, 0, 0x22), "PSO/"))
			continue
		}
		fn, data := protocol.ParseWriteFileChunk(p.Payload)
		d.Files[fn] = append(d.Files[fn], data...)
	}
	var binPRS, datPRS []byte
	for fn, data := range d.Files {
		if strings.HasSuffix(fn, ".bin") {
			binPRS = data
		} else {
			datPRS = data
		}
	}
	var err error
	if d.Bin, err = prs.Decompress(binPRS, 0); err != nil {
		return nil, err
	}
	if d.Dat, err = prs.Decompress(datPRS, 0); err != nil {
		return nil, err
	}
	if d.Quest, err = quest.Import("downloaded", binPRS, datPRS); err != nil {
		return nil, err
	}
	c.logf("downloaded quest %q: %d enemies, dialogue %q", d.Quest.Name, d.Quest.EnemyCount(), firstString(d.Quest))
	return d, nil
}

func firstString(q *quest.Quest) string {
	if len(q.Strings) > 0 {
		return protocol.StripColor(q.Strings[0].Text)
	}
	return ""
}

func complete(files map[string][]byte, sizes map[string]int) bool {
	for fn, size := range sizes {
		if len(files[fn]) < size {
			return false
		}
	}
	return true
}

// SimulateCheatedDrops announces drops no unmodified game could make, the
// way a modified leader client could: a Saber ground to +99 with 120%
// Native, a Monomate re-announced under an ID already used, and a drop
// from every one of the enemies SimulateCombat killed (more than the drop
// tables give), then reports a kill after a single point of damage.
func (c *Client) SimulateCheatedDrops(enemies int) {
	for e := 0; e < enemies; e++ {
		it := protocol.FloorItem{Data1: [12]byte{0x03, 0x00, 0x00, 0, 0, 1}, ID: uint32(0x00010000+c.ClientID<<8) | uint32(0x40+e)}
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromEnemy, uint16(c.EnemyBase+e), 50, 10, it))
	}
	base := uint32(0x00010000+c.ClientID<<8) | 0x80
	hacked := protocol.FloorItem{Data1: [12]byte{0x00, 0x01, 0x00, 99, 0, 0, 1, 120}, ID: base}
	mate := protocol.FloorItem{Data1: [12]byte{0x03, 0x00, 0x00, 0, 0, 1}, ID: base + 1}
	c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromBox, 9, 70, 20, hacked))
	c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromBox, 9, 71, 21, mate))
	c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromBox, 9, 72, 22, mate))
	// A one-hit kill: the next enemy dies after 1 damage, which the damage
	// check flags when the disc's enemy stats are loaded.
	c.Send(protocol.CmdGameCommand, 0, protocol.BuildEnemyHit(uint16(c.EnemyBase+enemies), 1, true))
}

// SimulateCombat sends a realistic sequence: warp to Forest 1, hit enemies
// (cumulative damage), kill them, pick up a drop, get hit, and optionally die.
func (c *Client) SimulateCombat(enemies int, die bool) {
	c.Send(protocol.CmdGameCommand, 0, protocol.BuildFloorChange(c.ClientID, 1))
	c.Floor = 1
	c.Move(1, 50, 7, 3)
	for e := 0; e < enemies; e++ {
		total := uint16(0)
		for hit := 0; hit < 3; hit++ {
			total += uint16(25 + 10*hit + e)
			c.Send(protocol.CmdGameCommand, 0, protocol.BuildEnemyHit(uint16(c.EnemyBase+e), total, hit == 2))
		}
	}
	// The last enemy drops a Monomate, which this client picks up. Real
	// clients send 6x5F from the leader and 6x59 for the pickup; the mock
	// sends both itself, which the server treats the same way.
	if enemies > 0 {
		id := uint32(0x00010000+c.ClientID<<8) | uint32(enemies)
		item := protocol.FloorItem{Data1: [12]byte{0x03, 0x00, 0x00, 0, 0, 1}, ID: id}
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromEnemy, uint16(c.EnemyBase+enemies-1), 52, 8, item))
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildPickUp(c.ClientID, 1, id))
		// A box drops a Saber +2 with 15% vs. A.Beast and some meseta,
		// both left on the floor.
		saber := protocol.FloorItem{Data1: [12]byte{0x00, 0x01, 0x00, 2, 0, 0, 2, 15}, ID: id + 0x100}
		cash := protocol.FloorItem{Data1: [12]byte{0x04}, ID: id + 0x200, Amount: 40 + 10*c.ClientID}
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromBox, 7, 60, 12, saber))
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildDropItem(1, protocol.DropFromBox, 7, 61, 14, cash))
	}
	hp := uint16(200)
	for i := 0; i < 3; i++ {
		hp -= 40
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildPlayerHit(c.ClientID, hp))
	}
	if die {
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildPlayerHit(c.ClientID, 0))
		c.Send(protocol.CmdGameCommand, 0, protocol.BuildPlayerDied(c.ClientID))
	}
}
