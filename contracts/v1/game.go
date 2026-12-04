package v1

import (
	"regexp"
	"time"
)

const (
	// Older workers and stored task histories can report these deadlines.
	GameReasonAuthorTimeout = "author_timeout"
	GameReasonBuildTimeout  = "build_timeout"
	GameReasonScope         = "game_too_large"
)

const MaxGameImages = 4
const MaxGameImageBytes = 2 << 20
const GamePayloadLimit = 3 << 20 // JSON base64 and the game brief.
const GameToolPath = "/v1/tools/game"

const GameRequestPath = "/v1/game-jobs"
const GameReceiptPath = "/v1/game-receipts"

// Request activity by query parameter so older workers can ignore the opt-in.
const GameActivityQuery = "activity"
const MaxGameActivities = 64
const MaxGameActivityText = 512

var gameID = regexp.MustCompile(`^[a-zA-Z0-9]{20,40}$`)

type GameJob struct {
	ID              string   `json:"id"`
	Images          [][]byte `json:"images,omitempty"`
	Brief           string   `json:"brief"`
	Suno            bool     `json:"suno,omitempty"`
	IncludeActivity bool     `json:"-"`
}

func GameID(id string) bool { return gameID.MatchString(id) }

type GameUpdate struct {
	ID        string        `json:"id"`
	Stage     string        `json:"stage"`
	URL       string        `json:"url,omitempty"`
	ExpiresAt time.Time     `json:"expires_at,omitempty"`
	Reason    string        `json:"reason,omitempty"`
	Activity  *GameActivity `json:"activity,omitempty"`
}

// GameActivity is a displayable Codex event. Activity updates carry no stage.
type GameActivity struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

func (u GameUpdate) Published() bool {
	return u.Stage == "done" && PageURL(u.URL) && !u.ExpiresAt.IsZero()
}

// GameFailureText describes terminal game outcomes for IRC and dashboard readers.
func GameFailureText(reason string) string {
	switch reason {
	case GameReasonScope:
		return "The requested game is too large for one build. Choose a smaller playable version."
	case "codex_auth":
		return "Codex needs a ChatGPT login."
	case "codex_limit":
		return "The Codex subscription limit was reached."
	case "codex":
		return "Codex could not finish the game."
	case "validation":
		return "The game did not pass its browser checks."
	case "botbin":
		return "Botbin publication could not be confirmed."
	case GameReasonAuthorTimeout:
		return "Codex reached its 30-minute authoring deadline."
	case GameReasonBuildTimeout:
		return "The 40-minute game build deadline expired."
	case "timeout":
		return "The game reached a time limit."
	case "not_permitted":
		return "Game creation was disabled for the requester before the build started."
	case "unavailable":
		return "The game worker is unavailable."
	default:
		return "The game worker could not finish."
	}
}
