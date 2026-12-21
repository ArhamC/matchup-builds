package riot

// Match is the part of match-v5's response this app uses.
type Match struct {
	Metadata struct {
		MatchID string `json:"matchId"`
	} `json:"metadata"`
	Info struct {
		GameCreation int64         `json:"gameCreation"` // ms since epoch
		GameDuration int64         `json:"gameDuration"` // seconds
		GameVersion  string        `json:"gameVersion"`  // e.g. "16.24.734.1234"
		QueueID      int           `json:"queueId"`
		Participants []Participant `json:"participants"`
	} `json:"info"`
}

// Participant is one of the ten players in a game.
type Participant struct {
	PUUID                     string `json:"puuid"`
	ParticipantID             int    `json:"participantId"`
	ChampionID                int    `json:"championId"`
	ChampionName              string `json:"championName"`
	TeamID                    int    `json:"teamId"`
	TeamPosition              string `json:"teamPosition"` // TOP, JUNGLE, MIDDLE, BOTTOM, UTILITY
	Win                       bool   `json:"win"`
	GameEndedInEarlySurrender bool   `json:"gameEndedInEarlySurrender"`
	Summoner1ID               int    `json:"summoner1Id"`
	Summoner2ID               int    `json:"summoner2Id"`
	Perks                     Perks  `json:"perks"`
}

// Perks are a player's runes.
type Perks struct {
	StatPerks struct {
		Offense int `json:"offense"`
		Flex    int `json:"flex"`
		Defense int `json:"defense"`
	} `json:"statPerks"`
	Styles []struct {
		Description string `json:"description"` // primaryStyle or subStyle
		Style       int    `json:"style"`
		Selections  []struct {
			Perk int `json:"perk"`
		} `json:"selections"`
	} `json:"styles"`
}

// Timeline is match-v5's timeline: what happened, minute by minute.
type Timeline struct {
	Info struct {
		Frames []struct {
			Events []Event `json:"events"`
		} `json:"frames"`
	} `json:"info"`
}

// Event is one timeline event. Only the fields we read are listed.
type Event struct {
	Type          string `json:"type"` // ITEM_PURCHASED, ITEM_UNDO, SKILL_LEVEL_UP...
	Timestamp     int64  `json:"timestamp"`
	ParticipantID int    `json:"participantId"`
	ItemID        int    `json:"itemId"`
	BeforeID      int    `json:"beforeId"`  // for ITEM_UNDO: the item that was undone
	SkillSlot     int    `json:"skillSlot"` // 1=Q 2=W 3=E 4=R
	LevelUpType   string `json:"levelUpType"`
}
