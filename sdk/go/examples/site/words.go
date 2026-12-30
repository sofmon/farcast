package main

// Every sentence the program itself says to a visitor is in this file, so that
// whoever keeps the words of the site can read and change them in one place.
// They follow the rules for the words in website/README.md: plain words first,
// and "locked" for encrypted.
//
// The three sentences for a board with nothing to show come from
// docs/design/discussion-board-design.md, section 5.
const (
	siteName = "FarCast"

	// The list of conversations. The site's builder names the board by the
	// same title in its bar and its foot (website/build/site.go): whoever
	// changes one changes the other.
	boardLabel     = "The board"
	boardTitle     = "Conversations"
	boardDesc      = "What people have written on the FarCast board. Every post was read by a person before it was shown."
	boardLead      = "What people have written here about FarCast. A person read every post before it was shown."
	listLabel      = "Conversations"
	listHeading    = "The liveliest come first"
	listLead       = "New posts make a conversation livelier, and new people even more. All of it counts for less as the days pass. We choose the titles, and none names a person."
	lastPostOn     = "Last post on "
	nobodyHeading  = "Nobody has written yet"
	nobodySentence = "When somebody does, the conversation appears here."

	// The summaries, of all conversations and of one. An AI writes them, and
	// the owner reads each before anybody else does. The day is put where %s
	// stands.
	summaryLabel = "Summary"
	goalsHeading = "Where people want FarCast to go"
	goalsLead    = "An AI looked for what the liveliest conversations have in common. These are wishes, and we promise none of them."
	goalMissing  = "Write what is missing"
	shortHeading = "In short"
	summaryLead  = "An AI wrote this on %s, and a person read it before it was shown. It can be wrong. What people wrote is what counts."
	noSummary    = "There is no summary right now."

	// The pages of the list, and of a long conversation.
	pageOf     = "Page %d of %d"
	pageBefore = "Previous"
	pageAfter  = "Next"

	// One conversation.
	conversationDesc  = "A conversation on the FarCast board."
	conversationLead  = "A conversation on the board. A name is whatever its writer chose, and may be made up."
	postsLabel        = "Posts"
	postsHeading      = "What was written"
	postsLead         = "The oldest post comes first. The mark beside a name tells two writers apart who chose the same name."
	takenBackSentence = "Taken back by the writer."
	removedSentence   = "This post was removed."

	// The board when storage does not answer. A locked storage is never an
	// empty board, so none of these says that nobody has written.
	lockedHeading   = "Locked away"
	lockedSentence  = "The conversations are locked away. They are not lost. They come back when the storage is unlocked."
	awayHeading     = "Out of reach"
	awaySentence    = "The conversations cannot be reached right now."
	loadingHeading  = "One moment"
	loadingSentence = "The conversations are being fetched from storage. Look again in a moment."

	// The board when storage stopped answering while the program still holds
	// what it read before. The time is put where %s stands.
	staleLockedHeading  = "Locked right now"
	staleLockedSentence = "The storage is locked right now, so you are reading the conversations as of %s. Nothing is lost. Newer posts appear when the storage is unlocked."
	staleAwayHeading    = "Out of reach right now"
	staleAwaySentence   = "The storage cannot be reached right now, so you are reading the conversations as of %s."

	unreadableHeading  = "Not all of it"
	unreadableSentence = "Some posts cannot be read right now, and are missing here."

	// Addresses that lead nowhere.
	noConversationTitle    = "No such conversation"
	noConversationSentence = "There is no conversation at this address."
	noConversationWhere    = "The conversations that are there stand in one list."
	noConversationButton   = "All conversations"
	noPageTitle            = "No such page"
	noPageSentence         = "There is no page at this address."
	noPageWhere            = "Every page of the site is listed below."
	noPageButton           = "To the first page"
	noNumberSentence       = "There is no page with this number."
	missingLabel           = "Not found"

	onThisPage = "On this page"
)

// The owner writes on the board under this name, and nobody else can use it
// (the design's section 4, "Ideas apart from people"). In a copy it comes
// from the owner's file, which is the design's step 3.
const ownerName = "FarCast"

// The form. Its sentences follow the design's section 4.
const (
	writeLabel   = "Write"
	writeTitle   = "Write on the board"
	writeDesc    = "Write on the FarCast board under a name you choose. A person reads every post before it is shown."
	writeLead    = "Choose a name and write. You need no account and no email address. We read every post before others see it, so it can take days."
	beginHeading = "Begin a conversation"
	beginLead    = "Write what you want to talk about. When we let your post through, we give the conversation a short title."
	beginAsk     = "Something else on your mind?"
	addHeading   = "Add to this conversation"
	addLead      = "Choose a name and write. You need no account and no email address. We read every post before others see it, so it can take days."

	// Why a form came back. The text that was sent is in it again.
	notSentHeading       = "Not sent"
	notStoredSentence    = "Your post was not stored, because the storage does not answer right now. Please keep a copy of your text, and try again later."
	busySentence         = "Too many people are writing at this moment. Nothing of yours was stored or changed. Please keep a copy of your text, and try again in a minute."
	trapSentence         = "A field that must stay empty was filled in, perhaps by your browser. Your post was not sent. Please send it again."
	staleSentence        = "This form was open for too long, or the site was updated since you opened it. Your text is still here. Please send it again."
	fastSentence         = "That came sooner than a person writes. Your text is still here. Please read it over and send it again."
	noNameSentence       = "Please choose a name."
	longNameSentence     = "A name can have up to 40 characters."
	ownersNameSentence   = "That is the name we write under ourselves. Please choose another."
	noWordsSentence      = "There is nothing in your post yet."
	longWordsSentence    = "Your post has %d characters, and 4,000 fit. Please shorten it."
	noTickSentence       = "Nothing is stored without your yes to the three sentences. Please tick the box if you agree."
	unknownSentence      = "This username and password are not known here. If you are new, leave both fields empty."
	blockedSentence      = "This password was blocked, and nobody can write with it any more. To write, leave both fields empty and begin as somebody new."
	quietSentence        = "You may write here again from %s."
	quietForGoodSentence = "You may not write here any more."
	todaySentence        = "You have written today. It is one post a day, by the calendar in UTC. The next one can be sent after midnight UTC."
	oneTrySentence       = "Your first post still waits to be read. You can send the next one when we have let it through."
	beginAnewSentence    = "Your first post was not let through. To write again, leave both fields empty and begin as somebody new."
	tooManySentence      = "Too many new people wrote from your network today. Try tomorrow, or send us an email."
	tooManyUnknown       = "We could not count just now how much came from your network. Please try again in a minute."
	closedToNewSentence  = "Right now only people who have a post on the board can write here. If you are new, please send us your first post by email."
	waitingFullSentence  = "Too many posts wait to be read. The form opens again when we have read some. You can also send us an email."
	waitingFullForNew    = "Too many posts from new people wait to be read. The form opens for you again when we have read some. You can also send us an email."
	dayFullSentence      = "The board has taken as many posts today as it takes in a day. The form opens again after midnight UTC."
	dayFullForNew        = "As many new people have written today as the board takes in a day. Try again after midnight UTC, or send us an email."
	boardFullSentence    = "The board is full, and takes no more posts until we have made room. You can send us an email."
	conversationGone     = "The conversation you wrote in is not there any more. Your text is still here, and you can send it as the beginning of a new one."
	noPostSentence       = "There is no post of yours from that day."
	noDaySentence        = "Please give the day of the post."
	notOursSentence      = "These are not a username and password from this board, or the password was blocked."

	// The form while nobody can write.
	closedHeading        = "The form is closed"
	closedLockedSentence = "Nobody can write while the conversations are locked. The form opens again when the storage is unlocked."
	closedAwaySentence   = "Nobody can write while the storage cannot be reached."
	closedToNewHeading   = "Closed to new people right now"

	// What a form is answered with.
	sentLabel    = "Sent"
	sentTitle    = "Your post waits to be read"
	sentLead     = "We read every post before others see it, so it can take days. A post that we do not let through is deleted at once."
	sentWhere    = "Until then, the conversations are where they were."
	againTitle   = "This post was sent before"
	againLead    = "It arrived the first time, and waits to be read. Nothing was stored twice."
	saveHeading  = "Do you want to write again as %s, or take this post back later?"
	keptLabel    = "Saved"
	keptTitle    = "That is all"
	keptLead     = "If your phone or browser asked, it has your username and password now. It fills them in the next time you write here."
	backLabel    = "Yours"
	backTitle    = "Take a post back"
	backDesc     = "Remove your own post from the FarCast board."
	backLead     = "With the password that your phone or browser saved, you remove your own post at once, whether it still waits or is shown. Its text is deleted. Where others could already read it, one line stays: Taken back by the writer."
	goneTitle    = "Your post is gone"
	goneLead     = "Your post is gone. The ideas in it stay free, as you agreed when you sent it."
	blockTitle   = "Block your password"
	blockDesc    = "Block the password you write on the FarCast board with."
	blockLead    = "If somebody else has your password, block it here. From then on nobody can write or take a post back with it, and neither can you. That is final: nobody can undo it, and we cannot either. Your posts stay. To write again, you begin as somebody new."
	blockedTitle = "The password is blocked"
	blockedLead  = "Nobody can write or take a post back with it any more. Your posts stay where they are. To write again, begin as somebody new."
	toTheBoard   = "To the conversations"

	// Answers to something that is not a form of this site. No browser
	// showing one of its pages sends these, so they are plain lines.
	onlyReading   = "This address only answers to reading."
	onlyAForm     = "This address takes an ordinary web form and nothing else."
	fromElsewhere = "This form can only be sent from this site's own pages."
	tooMuch       = "That is more than a form here may hold."
)

// The words in the form itself, which a layout puts beside its fields.
type formText struct {
	Trap, Name, NameHint, Words, WordsHint string
	Agree, Tick                            string
	Before, BeforeHint, Username, Password string
	BackLink, BlockLink                    string
	Send, NoteDay, NotePublic, Reach       string
	Save, SaveButton, SaveHint, AsText     string
	Day, DayHint, BackButton, BlockButton  string
	BeforeFill, WriteLink                  string
}

var formWords = formText{
	Trap:       "Leave this field empty",
	Name:       "Your name here",
	NameHint:   "Any name you choose. It may be made up.",
	Words:      "Your post",
	WordsHint:  "Plain text, up to 4,000 characters. An address in it is not a link.",
	Agree:      "What you agree to",
	Tick:       "I agree to these three sentences.",
	Before:     "Written here before?",
	BeforeHint: "If your phone or browser saved a password from this board, it fills in both. If you are new here, leave both empty: you need no password to begin.",
	Username:   "Username",
	Password:   "Password",
	BackLink:   "Take a post back",
	BlockLink:  "Block your password",
	Send:       "Send it to be read",
	NoteDay:    "One post a day. A post that we refuse is deleted at once, and one that waits for 30 days unread is deleted too.",
	NotePublic: "Everyone can read what we let through, under the name you choose, and we may have an AI outside our FarCast sum it up. The cloud provider of farcast.one, which is Google, carries your connection and keeps the locked post, so it can probably tell which internet address a post came from.",
	Reach:      "How to reach us, also to report a post.",
	Save:       "Let your phone or browser save this. If you lose it, nobody can give it back to you, and we cannot either.",
	SaveButton: "Save them",
	SaveHint:   "When you press the button, your phone or browser asks whether to save them. This page is shown once.",
	AsText:     "If you keep such things elsewhere, here they are as text.",
	Day:        "The day of the post",
	DayHint:    "The day that stands beside your post. For one that still waits to be read, it is the day you sent it, by the calendar in UTC.",
	BackButton: "Take it back",

	BlockButton: "Block it for good",
	BeforeFill:  "Your phone or browser fills in the username and the password, if it saved them.",
	WriteLink:   "Write a post",
}

// sentences says why a form was refused, in the words its writer reads.
var sentences = map[refusal]string{
	refStorage:           notStoredSentence,
	refUnknown:           unknownSentence,
	refBlocked:           blockedSentence,
	refToday:             todaySentence,
	refOneTry:            oneTrySentence,
	refBeginAnew:         beginAnewSentence,
	refTooMany:           tooManySentence,
	refTooManyUnknown:    tooManyUnknown,
	refClosedToNew:       closedToNewSentence,
	refWaitingFullForNew: waitingFullForNew,
	refDayFullForNew:     dayFullForNew,
	refWaitingFull:       waitingFullSentence,
	refDayFull:           dayFullSentence,
	refBoardFull:         boardFullSentence,
	refNoConversation:    conversationGone,
	refNoPost:            noPostSentence,
}
