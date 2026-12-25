package account

import "strings"

// Passwords somebody guessing would try first.
//
// One password opens the website and every character of the account, and a
// character's name — half of a game login — is public. What keeps a guesser
// out is the limit on wrong passwords (throttle.go): a handful of tries, and
// after that a few an hour. That limit is worth what the first few hundred
// guesses are worth, so a new password that would be among them is refused:
// a common word however it is decorated, a run of keys, a short thing
// repeated, or a name the guesser already knows (the address, a character,
// the site).
//
// It is not a leaked-password database and need not be one: those answer an
// attacker who tries millions. Nothing is asked of the kinds of character in
// a password either; such rules produce "Password1!", which this refuses.
// Only new passwords are looked at. One that is already set keeps working.

// commonWords are what common passwords are made of, in the form forms()
// reduces a password to: lower case, letters, no decoration.
var commonWords = wordSet(`
	password passwort passwd passcode passphrase pass mypassword newpassword
	secret letmein welcome login access admin administrator root user guest
	test testing tester changeme change default master trustno trustnoone
	hello helloworld whatever nothing something somebody forever freedom
	internet computer samsung google apple microsoft facebook youtube twitter
	discord minecraft roblox pokemon pikachu charizard nintendo playstation
	xbox xboxlive steam gamer gaming games player legend champion

	runescape oldschool osrs jagex zezima goscape lostcity varrock lumbridge
	falador ardougne draynor karamja wilderness gielinor zamorak saradomin
	guthix abyssal abyssalwhip partyhat santahat runite adamant mithril
	dragonscim scimitar firecape goblin wizard warrior knight ranger mage
	archer hunter slayer killer

	iloveyou iloveu ilovegod loveme lovely lover love loveyou lovers babygirl
	baby angel angels princess prince queen king kingdom sweetheart sweety
	sunshine sunflower flower flowers butterfly rainbow summer winter spring
	autumn monday friday sunday january december november october september
	august chocolate cookie cookies cheese banana orange purple yellow green
	silver golden diamond crystal

	dragon monkey tiger tigers eagle eagles lion lions panther dolphin
	dolphins wolf wolves shadow phoenix falcon horse horses chicken spider
	buster tigger ginger pepper bailey maggie snoopy scooby garfield
	batman superman spiderman ironman hulk joker starwars startrek matrix
	naruto sasuke pirate ninja samurai cowboy cowboys zombie demon devil
	jesus jesuschrist christ blessed heaven
	football soccer baseball basketball hockey tennis golf liverpool arsenal
	chelsea barcelona realmadrid juventus manchester manutd yankees lakers
	steelers ferrari porsche mercedes corvette mustang harley yamaha honda
	metallica nirvana slipknot eminem guitar music beatles

	michael michelle jessica jennifer ashley amanda nicole daniel danielle
	jordan thomas robert charlie charles andrew andrea matthew joshua anthony
	william james george richard steven patrick justin brandon austin tyler
	taylor hannah samantha elizabeth stephanie christopher christian alexander
	alexandra benjamin nicholas jonathan victoria vanessa jasmine melissa
	martin maria marina oliver oscar sophie natasha sabrina
	america australia canada england london paris berlin

	biteme fuckyou fuckoff fuckme asshole bullshit bitch pussy sexy badboy
	badass bigdick blowjob
	qwerty qwertz azerty asdf asdfgh zxcvbn qazwsx

	maverick bigdaddy redskins williams johnson jackson marshall simpson
	butthead cocacola pepsi swordfish elephant penguin kitten kitty puppy
	marlboro hardcore blackjack snowball midnight bluebird einstein explorer
	fireball goldfish godzilla scorpion skywalker darkness lightning thunder
	destiny heather nascar newyork texas california packers raiders cowgirl
	redsox rangers rocket sparky spartan spartans vampire wildcats paradise
	scooter cheyenne peanut pookie smokey precious beautiful gorgeous
	handsome lollipop strawberry blueberry watermelon pineapple carolina
	mypass letmeinnow opensesame password123 abcabc testpassword hacker
	hacked security private money dollars rich millionaire lucky luckyone
	friend friends bestfriend family mother father daddy mommy sister brother
`)

// keyRuns are the rows, columns and orders a hand or an eye runs along.
var keyRuns = func() []string {
	runs := []string{
		"01234567890", "abcdefghijklmnopqrstuvwxyz",
		"qwertyuiop", "asdfghjkl", "zxcvbnm", // rows
		"qwertzuiop", "azertyuiop", "yxcvbnm",
		"1qaz2wsx3edc4rfv5tgb6yhn7ujm", "qazwsxedcrfvtgbyhnujm", // columns
		"1q2w3e4r5t6y7u8i9o0p", "q1w2e3r4t5y6u7i8o9p0", "a1b2c3d4e5f6g7h8",
		"147258369", "159753", // the number pad
		"!@#$%^&*()",
	}
	for _, r := range runs {
		b := []byte(r)
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
		runs = append(runs, string(b))
	}
	return runs
}()

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		set[w] = true
	}
	return set
}

// minKnownWord is the shortest word a password is compared with. What is
// left of a good password without its digits can be a letter or two.
const minKnownWord = 3

// guessable reports whether password would be among the first tried by
// somebody who knows the words in known: the address, the character names,
// the name of the site.
func guessable(password string, known ...string) bool {
	if password == "" {
		return false
	}
	password = strings.ToLower(password)
	// A few keys pressed over and over, or something very short repeated.
	if distinctBytes(password) < 4 || len(unrepeated(password)) <= 4 {
		return true
	}
	knownForms := map[string]bool{}
	for _, k := range known {
		for f := range forms(strings.ToLower(k)) {
			knownForms[f] = true
		}
	}
	for f := range forms(password) {
		if commonWords[f] || knownForms[f] || isKeyRun(f) {
			return true
		}
	}
	return false
}

// forms are the words s comes down to when its decoration is taken off:
// digits and signs before and after it ("dragon99!"), signs inside it
// ("let-me-in"), digits and signs written for letters ("p@ssw0rd"), and the
// word written more than once.
func forms(s string) map[string]bool {
	out := map[string]bool{}
	add := func(f string) {
		if f = unrepeated(f); len(f) >= minKnownWord {
			out[f] = true
		}
	}
	s = unrepeated(s)
	left := strings.TrimLeftFunc(s, notLetter)
	right := strings.TrimRightFunc(s, notLetter)
	for _, t := range []string{s, left, right, strings.TrimRightFunc(left, notLetter), strings.TrimFunc(s, sign)} {
		add(t)
		add(lettersFor(t, "i"))
		add(lettersFor(t, "l"))
		add(strings.Map(func(r rune) rune {
			if sign(r) {
				return -1
			}
			return r
		}, t))
	}
	return out
}

func notLetter(r rune) bool { return r < 'a' || r > 'z' }
func sign(r rune) bool      { return notLetter(r) && (r < '0' || r > '9') }

// lettersFor undoes the usual writing of digits and signs for letters. one
// is what 1 and ! stand for, which is either of two.
func lettersFor(s, one string) string {
	return strings.NewReplacer("0", "o", "1", one, "!", one, "3", "e", "4", "a", "@", "a",
		"5", "s", "$", "s", "7", "t", "+", "t", "8", "b", "9", "g").Replace(s)
}

// unrepeated is the shortest piece s is a repetition of, s itself for most.
func unrepeated(s string) string {
	for n := 1; n <= len(s)/2; n++ {
		if len(s)%n == 0 && strings.Repeat(s[:n], len(s)/n) == s {
			return s[:n]
		}
	}
	return s
}

func distinctBytes(s string) int {
	seen := map[byte]bool{}
	for i := range len(s) {
		seen[s[i]] = true
	}
	return len(seen)
}

// isKeyRun reports whether s is made of nothing but runs, each at least
// three keys long: "12345678", "qwerty123", "zaq12wsx", "aaabbbccc".
func isKeyRun(s string) bool {
	const minRun = 3
	// ends[i]: s[:i] is made of runs.
	ends := make([]bool, len(s)+1)
	ends[0] = true
	for i := range len(s) {
		if !ends[i] {
			continue
		}
		for j := i + minRun; j <= len(s); j++ {
			piece := s[i:j]
			if distinctBytes(piece) == 1 {
				ends[j] = true
				continue
			}
			for _, r := range keyRuns {
				if strings.Contains(r, piece) {
					ends[j] = true
					break
				}
			}
		}
	}
	return ends[len(s)]
}
