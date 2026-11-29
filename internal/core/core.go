// Package core holds the types shared by every askclean package.
//
// The central idea: askclean never decides on its own. Detectors produce
// Items (with an explanation and a recommendation); the person reviews each
// one and sets a Decision; only items explicitly marked are acted on, and only
// after a final confirmation that lists the exact actions.
package core

import "fmt"

// Risk says how much a person can lose by deleting an item.
type Risk int

const (
	// RiskSafe: regenerates automatically (caches, build output). Cost of
	// deleting is only re-download / rebuild time.
	RiskSafe Risk = iota
	// RiskCaution: something may be lost (offline data, logins, settings,
	// a long re-download, an app that stops working until reinstalled).
	// Whether the item comes back by itself is Regen's job, not Risk's:
	// emptying the Trash is caution and never comes back.
	RiskCaution
	// RiskCareful: personal data, or cannot be regenerated. Only delete if
	// sure; usually better to move it to another drive.
	RiskCareful
)

func (r Risk) String() string {
	switch r {
	case RiskSafe:
		return "safe"
	case RiskCaution:
		return "caution"
	case RiskCareful:
		return "careful"
	}
	return fmt.Sprintf("Risk(%d)", int(r))
}

// Regen says whether the item comes back by itself after deletion.
type Regen int

const (
	RegenUnknown Regen = iota
	RegenYes           // rebuilt automatically when needed
	RegenPartly        // some of it comes back (e.g. app recreates folder, but data is gone)
	RegenNo            // gone for good
)

func (r Regen) String() string {
	switch r {
	case RegenYes:
		return "yes"
	case RegenPartly:
		return "partly"
	case RegenNo:
		return "no"
	}
	return "unknown"
}

// Category groups items in the table.
type Category string

const (
	CatCache     Category = "cache"
	CatBuild     Category = "build"     // node_modules, .next, target, DerivedData ...
	CatInstaller Category = "installer" // .dmg .pkg .exe .msi .AppImage ...
	CatLogs      Category = "logs"
	CatTrash     Category = "trash"     // the Trash / Recycle Bin itself
	CatVM        Category = "vm"        // emulators, VM images, Docker, model files
	CatApp       Category = "app"       // installed applications
	CatMedia     Category = "media"     // videos / photos (personal)
	CatDuplicate Category = "duplicate" // identical copies of a file
	CatLarge     Category = "large"     // big folder/file with no known rule: person decides
)

// Recommendation is askclean's suggestion; the person always decides.
type Recommendation int

const (
	RecReview Recommendation = iota // no opinion: look at it yourself
	RecDelete                       // safe to delete
	RecKeep                         // keep it
	RecMove                         // move to another drive rather than delete
	RecAdvice                       // askclean will not delete this itself; follow Item.Advice
)

func (r Recommendation) String() string {
	switch r {
	case RecDelete:
		return "delete"
	case RecKeep:
		return "keep"
	case RecMove:
		return "move to another drive"
	case RecAdvice:
		return "see advice"
	}
	return "review"
}

// Item is one row of the checklist: something that takes space, with
// everything the person needs to decide about it.
type Item struct {
	// Key is a stable identifier (RuleID + "|" + first path) used to resume a
	// saved checklist. Two items with the same Key are the same thing.
	Key string
	// Group: items sharing a Group are numbered #N a, #N b, ... (e.g. every
	// Android emulator, every installer in Downloads).
	Group string
	// Title is a short label, e.g. "Chrome cache" or "Pixel_7_API_34.avd".
	Title string
	// Paths are absolute. Usually one; several when one item covers e.g.
	// every node_modules under a folder.
	Paths []string
	// Size is the space freed if deleted (allocated bytes, hard links counted once).
	Size int64
	// Files is the number of regular files.
	Files int64

	RuleID      string // "" when no rule matched (CatLarge)
	Category    Category
	Risk        Risk
	Regenerates Regen
	Recommend   Recommendation

	What   string // what this is, in plain words
	Effect string // what happens if it is deleted
	Reason string // why askclean recommends what it recommends
	Advice string // extra steps: "Quit Chrome first", or the command to run for RecAdvice items

	// AdviceOnly: askclean refuses to delete this itself (needs admin rights
	// or an app-specific command, e.g. `docker system prune`). The person is
	// shown Advice instead.
	AdviceOnly bool

	// Protected is set by the protect package: the item (or something inside
	// it) is on the person's protected list or is a system location.
	// Protected items are shown but can never be marked.
	Protected   bool
	ProtectedBy string
}

// Decision is what the person chose for an item.
type Decision int

const (
	Undecided Decision = iota
	Keep
	MarkDelete // delete (Trash by default)
	MarkMove   // move to another drive, verify, then delete the original
)

func (d Decision) String() string {
	switch d {
	case Keep:
		return "keep"
	case MarkDelete:
		return "delete"
	case MarkMove:
		return "move"
	}
	return "undecided"
}

// Entry is an Item plus the person's decision and its checklist number.
type Entry struct {
	Num      string // "#3", "#9b"
	Item     Item
	Decision Decision
	MoveTo   string // destination folder when Decision == MarkMove
}
