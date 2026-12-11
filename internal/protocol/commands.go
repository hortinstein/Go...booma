// Package protocol contains the PSO Dreamcast v2 wire format: packet framing,
// command numbers, and encoders/decoders for the structures the server uses.
//
// Layouts follow fuzziqersoftware/newserv's CommandFormats.hh (the most
// complete public reference of the PSO protocol) and the Sylverant
// documentation. Every struct below notes its size so it can be checked
// against those references.
package protocol

// Command numbers (header byte 0). "S->C" = server to client, "C->S" =
// client to server. Comments give the client's internal function name where
// known, since those names explain what Sega intended.
const (
	CmdMessageBox    = 0x01 // S->C small message box (RcvError)
	CmdStartCrypt    = 0x02 // S->C welcome/encryption start on every server after the first
	CmdClientConfig  = 0x04 // S->C set guild card number (and "player tag")
	CmdDisconnect    = 0x05 // C->S client is about to disconnect
	CmdChat          = 0x06 // both: chat message
	CmdShipSelect    = 0x07 // S->C ship/block select menu (RcvDirList)
	CmdGameList      = 0x08 // both: request / send game list
	CmdMenuInfo      = 0x09 // C->S request info text for a menu item
	CmdMenuSelect    = 0x10 // C->S menu item chosen (SndAction)
	CmdShipInfo      = 0x11 // S->C info text for menu item (lower-right box)
	CmdWriteFile     = 0x13 // S->C one 0x400-byte chunk of an online quest file
	CmdWelcome       = 0x17 // S->C welcome/encryption start at the login server
	CmdRedirect      = 0x19 // S->C reconnect to another address/port
	CmdLargeMessage  = 0x1A // S->C large message box (RcvText)
	CmdPing          = 0x1D // both
	CmdGuildSearch   = 0x40 // C->S guild card search
	CmdOpenFile      = 0x44 // S->C begin online quest file download
	CmdGameCommand   = 0x60 // both: broadcast subcommand (6x..)
	CmdPlayerData    = 0x61 // C->S character data (inventory + appearance + stats)
	CmdTargetCommand = 0x62 // both: subcommand to one client (header flag = target)
	CmdJoinGame      = 0x64 // S->C you joined a game
	CmdAddToGame     = 0x65 // S->C another player joined your game
	CmdLeaveGame     = 0x66 // S->C a player left your game
	CmdJoinLobby     = 0x67 // S->C you joined a lobby
	CmdAddToLobby    = 0x68 // S->C another player joined your lobby
	CmdLeaveLobby    = 0x69 // S->C a player left your lobby
	CmdLargeBcast    = 0x6C // both: like 60, no 0x400 size limit
	CmdLargeTarget   = 0x6D // both: like 62, no 0x400 size limit
	CmdDoneLoading   = 0x6F // C->S finished loading a game
	CmdSimpleMail    = 0x81
	CmdLobbyList     = 0x83 // S->C lobby teleporter list
	CmdChangeLobby   = 0x84 // C->S choose lobby
	CmdArrowUpdate   = 0x88
	CmdLobbyName     = 0x8A // both: request / send lobby or game name
	CmdLoginV1       = 0x93 // C->S DCv1 login (we accept it but target v2)
	CmdRequestData   = 0x95 // S->C ask client to send 61 (RcvRecognition)
	CmdSaveInfo      = 0x96 // C->S character save counter
	CmdEnableSave    = 0x97 // S->C allow memory card save
	CmdLeaveGameReq  = 0x98 // C->S leaving game, followed later by 84
	CmdTimeAccepted  = 0x99 // C->S reply to B1
	CmdLoginCheck    = 0x9A // C->S first login (serial/access key); S->C result in flag
	CmdRegister      = 0x9C // both: registration
	CmdLogin         = 0x9D // C->S DCv2 login
	CmdShipList      = 0xA0 // C->S request ship list / S->C ship menu
	CmdBlockList     = 0xA1 // C->S request block list / S->C block menu
	CmdQuestMenu     = 0xA2 // C->S open quest counter / S->C quest list
	CmdQuestInfo     = 0xA3 // S->C quest long description
	CmdQuestCancel   = 0xA9 // C->S closed quest menu
	CmdTextMessage   = 0xB0 // S->C scrolling text message
	CmdServerTime    = 0xB1 // both
	CmdChoiceSearch  = 0xC0
	CmdCreateGame    = 0xC1 // C->S create game (DCv2)
	CmdRecordsUpdate = 0xC5
)

// Results for the 9A (S->C) account verification command (sent in header.flag).
const (
	LoginOK              = 0x00 // license OK, don't save to memory card
	LoginNeedsRegister   = 0x01 // client will send 9C
	LoginOKSave          = 0x02 // license OK, save to memory card
	LoginBadAccessKey    = 0x03
	LoginBadSerialNumber = 0x04
	LoginMaintenance     = 0x13
)

// Game subcommands (the first byte of a 60/62/6C/6D payload). Only the ones
// BoGoma inspects for telemetry are listed; everything else is forwarded
// untouched.
const (
	SubSendGuildCard   = 0x06
	SubSymbolChat      = 0x07
	SubEnemyState      = 0x0A // enemy hit: carries the enemy's total damage and flags
	SubSetFloor        = 0x1F
	SubSetPosition20   = 0x20
	SubInterLevelWarp  = 0x21
	SubChangeHP        = 0x2F
	SubChangeLevel     = 0x30
	SubStopMoving      = 0x3E
	SubSetPosition     = 0x3F
	SubWalk            = 0x40
	SubRun             = 0x42
	SubAttack1         = 0x43
	SubAttack2         = 0x44
	SubAttack3         = 0x45
	SubCastTech        = 0x47
	SubHitMinor        = 0x4B // player hit by enemy (<= 25% max HP)
	SubHitMajor        = 0x4C // player hit by enemy (> 25% max HP)
	SubPlayerDied      = 0x4D
	SubPlayerRevivable = 0x4E
	SubPlayerRevived   = 0x4F
	SubLobbyAnimation  = 0x58
	SubWordSelect      = 0x74
	SubWriteSwitchFlag = 0x05 // both: set/clear a switch flag (opens fences and doors)
	SubWarp            = 0x94 // server -> client: move to another floor (newserv G_InterLevelWarp_6x94)
)

// Enemy game_flags bit in 6x0A meaning "enemy is dead".
const EnemyFlagDead = 0x00000800

// SubcommandName returns a short human-readable name used by the packet log.
func SubcommandName(sub byte) string {
	switch sub {
	case SubSendGuildCard:
		return "SendGuildCard"
	case SubSymbolChat:
		return "SymbolChat"
	case SubEnemyState:
		return "EnemyHit"
	case SubSetFloor:
		return "SetFloor"
	case SubSetPosition20:
		return "SetPosition"
	case SubInterLevelWarp:
		return "InterLevelWarp"
	case SubChangeHP:
		return "ChangeHP"
	case SubChangeLevel:
		return "LevelUp"
	case SubStopMoving:
		return "StopMoving"
	case SubSetPosition:
		return "SetPosition"
	case SubWalk:
		return "Walk"
	case SubRun:
		return "Run"
	case SubAttack1, SubAttack2, SubAttack3:
		return "Attack"
	case SubCastTech:
		return "CastTech"
	case SubHitMinor, SubHitMajor:
		return "HitByEnemy"
	case SubPlayerDied:
		return "PlayerDied"
	case SubPlayerRevived:
		return "PlayerRevived"
	case SubLobbyAnimation:
		return "LobbyAnimation"
	case SubWordSelect:
		return "WordSelect"
	case SubPlayerRevivable:
		return "PlayerRevivable"
	case SubWriteSwitchFlag:
		return "SwitchFlag"
	case SubWarp:
		return "Warp"
	}
	// Names from newserv's CommandFormats.hh, seen from a real PSO Ver.2
	// client (internal/history decodes the item ones).
	if n, ok := moreSubNames[sub]; ok {
		return n
	}
	return ""
}

var moreSubNames = map[byte]string{
	0x0B: "DestroyObject", // a box or other breakable: u16 entity (0x4000 + object), u32, u32 object
	0x22: "SetInvisible", 0x23: "SetVisible",
	0x25: "EquipItem", 0x26: "UnequipItem", 0x27: "UseItem", 0x28: "FeedMag", 0x29: "DeleteItem",
	0x2A: "PlayerDropItem", 0x2C: "TalkToNPC", 0x31: "MedicalCenter",
	0x46: "AttackTargets", // what an attack connected with: u32 count, then u16 entity + u16 per target
	0x59: "PickUpItem", 0x5A: "PickUpRequest", 0x5D: "DropStackedItem", 0x5F: "DropItem", 0x60: "DropRequest",
	0x67: "TriggerSetEvent", // an enemy wave starts
	0x70: "SyncPlayer", 0x75: "SetQuestFlag",
	0x89: "SetKiller", // u16 entity that killed the sender (0x1000 + enemy index), sent just before 6x4D
}

// CommandName returns a short human-readable name for the packet log.
func CommandName(cmd byte) string {
	switch cmd {
	case CmdMessageBox:
		return "MessageBox"
	case CmdStartCrypt:
		return "StartEncryption"
	case CmdClientConfig:
		return "ClientConfig"
	case CmdDisconnect:
		return "Disconnect"
	case CmdChat:
		return "Chat"
	case CmdShipSelect:
		return "ShipSelectMenu"
	case CmdGameList:
		return "GameList"
	case CmdMenuInfo:
		return "MenuInfo"
	case CmdMenuSelect:
		return "MenuSelect"
	case CmdShipInfo:
		return "ShipInfo"
	case CmdWriteFile:
		return "WriteFile"
	case CmdWelcome:
		return "Welcome"
	case CmdRedirect:
		return "Redirect"
	case CmdLargeMessage:
		return "LargeMessage"
	case CmdPing:
		return "Ping"
	case CmdOpenFile:
		return "OpenFile"
	case CmdGameCommand:
		return "GameCommand"
	case CmdPlayerData:
		return "PlayerData"
	case CmdTargetCommand:
		return "TargetCommand"
	case CmdJoinGame:
		return "JoinGame"
	case CmdAddToGame:
		return "AddToGame"
	case CmdLeaveGame:
		return "LeaveGame"
	case CmdJoinLobby:
		return "JoinLobby"
	case CmdAddToLobby:
		return "AddToLobby"
	case CmdLeaveLobby:
		return "LeaveLobby"
	case CmdLargeBcast:
		return "LargeGameCommand"
	case CmdLargeTarget:
		return "LargeTargetCommand"
	case CmdDoneLoading:
		return "DoneLoading"
	case CmdLobbyList:
		return "LobbyList"
	case CmdChangeLobby:
		return "ChangeLobby"
	case CmdLobbyName:
		return "LobbyName"
	case CmdLoginV1:
		return "LoginV1"
	case CmdRequestData:
		return "RequestPlayerData"
	case CmdSaveInfo:
		return "SaveInfo"
	case CmdEnableSave:
		return "EnableSave"
	case CmdLeaveGameReq:
		return "LeaveGame"
	case CmdTimeAccepted:
		return "TimeAccepted"
	case CmdLoginCheck:
		return "LoginCheck"
	case CmdRegister:
		return "Register"
	case CmdLogin:
		return "Login"
	case CmdShipList:
		return "ShipList"
	case CmdBlockList:
		return "BlockList"
	case CmdQuestMenu:
		return "QuestMenu"
	case CmdQuestInfo:
		return "QuestInfo"
	case CmdQuestCancel:
		return "QuestMenuClosed"
	case CmdTextMessage:
		return "TextMessage"
	case CmdServerTime:
		return "ServerTime"
	case CmdCreateGame:
		return "CreateGame"
	}
	return ""
}
