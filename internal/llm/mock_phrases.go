package llm

import (
	"regexp"
	"slices"
	"strings"

	"insider-campaign/internal/segment"
)

// The phrases the mock knows, in folded form: lower case and without Turkish
// letters. A space stands for any white space.

const (
	turkishMonth  = `ocak|subat|mart|nisan|mayis|haziran|temmuz|agustos|eylul|ekim|kasim|aralik`
	englishMonth  = `january|february|march|april|may|june|july|august|september|october|november|december`
	turkishSeason = `ilkbahar|sonbahar|bahar|guz|yaz|kis`
	englishSeason = `spring|summer|autumn|fall|winter`
	turkishDay    = `pazartesi|sali|carsamba|persembe|cumartesi|cuma|pazar gunu`
	englishDay    = `monday|tuesday|wednesday|thursday|friday|saturday|sunday`
	turkishUnit   = `gun|hafta|ay|yil|sene`
	englishUnit   = `day|week|month|year`
)

// patterns fills in the shared parts and only matches whole words.
func patterns(list ...string) []*regexp.Regexp {
	fill := strings.NewReplacer(
		"{NUM}", `(?P<n>`+number+`)`, "{number}", number,
		"{MTR}", turkishMonth, "{MEN}", englishMonth, "{STR}", turkishSeason, "{SEN}", englishSeason,
		"{DTR}", turkishDay, "{DEN}", englishDay, "{UTR}", turkishUnit, "{UEN}", englishUnit,
		"{TL}", `\s*(?:tl|turk lirasi|lira|try|#)`,
		"{CITY}", cityName, "{CITIES}", cityList,
		" ", `\s+`,
	)
	all := make([]*regexp.Regexp, len(list))
	for i, p := range list {
		all[i] = regexp.MustCompile(`\b(?:` + fill.Replace(p) + `)\b`)
	}
	return all
}

// cities maps folded spellings, including common short names, to the ones the
// segment rules accept.
var cities = func() map[string]string {
	all := map[string]string{
		"antep": "Gaziantep", "urfa": "Şanlıurfa", "maras": "Kahramanmaraş", "afyon": "Afyonkarahisar",
	}
	for _, city := range segment.Cities {
		all[newText(city).folded] = city
	}
	return all
}()

var (
	// Longer names first, so that "gaziantep" isn't read as something shorter.
	cityName = func() string {
		var names []string
		for name := range cities {
			names = append(names, name)
		}
		slices.SortFunc(names, func(a, b string) int {
			if len(a) != len(b) {
				return len(b) - len(a)
			}
			return strings.Compare(a, b)
		})
		return `(?:` + strings.Join(names, "|") + `)`
	}()
	// "'daki", "'dan", "li" and so on.
	cityEnding = `'?(?:[dt][ae](?:ki(?:ler[a-z]*)?|n)?|l[iu](?:l[ae]r[a-z]*)?)`
	cityPrefix = `(?:` + cityName + `(?:` + cityEnding + `)?(?:\s*,\s*(?:(?:ve|veya|and|or)\s+)?|\s+(?:ve|veya|ya da|ile|and|or)\s+|\s*&\s*)(?:(?:in|from)\s+)?)*`
	cityList   = cityPrefix + cityName + `(?:` + cityEnding + `)?`
	anyCity    = regexp.MustCompile(`\b(` + cityName + `)(?:` + cityEnding + `)?\b`)

	// Our own shops are not about where the user lives.
	storeCity = patterns(
		`(?:yeni )?`+cityList+` (?:(?:yeni|acilan) )?(?:magaza|sube|depo)[a-z]*`,
		`(?:new )?(?:stores?|shops?|branch(?:es)?|offices?) (?:in|from) {CITIES}`, `(?:new )?{CITIES} (?:stores?|shops?|branch(?:es)?|offices?)`)
	notInCity = patterns(
		`{CITIES} disinda(?:ki(?:ler[a-z]*)?)?(?: (?:yasayan|oturan|bulunan|olan)[a-z]*)?`,
		`{CITIES} (?:yasa|otur|bulun|ol)ma(?:yan|yip)[a-z]*`,
		`(?:(?:living|live|lives|located|based) )?(?:outside(?: of)?|`+
			`(?:not|isn't|aren't) (?:living |based )?(?:in|from)|(?:do not|don't|doesn't|does not) live in) (?:the )?{CITIES}`)
	// These can go on, as in "except those in İzmir who ordered last week".
	exceptCityTurkish = patterns(
		`{CITIES}(?: (?:yasayan|oturan|bulunan))?(?: (?:kullanici|musteri|kisi)l[ae]r[a-z]*)? haric`,
		`{CITIES}(?: (?:yasayan|oturan|bulunan))? (?:kullanici|musteri|kisi)l[ae]r[a-z]* disinda(?:ki(?:ler[a-z]*)?)?`)
	exceptCityEnglish = patterns(
		`(?:excluding|except(?: for)?|other than)(?: (?:those|users|customers|people))?(?: (?:in|from))? (?:the )?{CITIES}`)
	inCityTurkish = patterns(
		`{CITIES} (?:ilinde|sehrinde|illerinde|sehirlerinde)(?:ki)?(?: (?:yasayan|oturan|bulunan|ikamet eden|olan)[a-z]*)?`,
		cityPrefix+cityName+cityEnding+`(?: (?:yasayan|oturan|bulunan|ikamet eden)[a-z]*)?`,
		`{CITIES} (?:kullanici|musteri)[a-z]*`)
	inCityEnglish = patterns(`(?:(?:living|live|lives|located|based) )?(?:in|from) {CITIES}`,
		`{CITIES}(?:[ -]based)? (?:users?|customers?|people|members?|shoppers?|subscribers?)`)
)

// Consent. The first list asks for something we never do. The second only
// repeats what we always do.
var (
	againstConsent = patterns(
		`(?:(?:sms|e-?posta|e-?mail|mail|iletisim|ileti|pazarlama) )?(?:izin|izni|onayi|onay|rizasi) (?:olmayan|vermeyen|vermemis|olmasa)[a-z]*`+
			`(?: (?:kullanicilar|musteriler|kisiler)[a-z]*)?(?: (?:bile|da|de|dahil))*`,
		`izinsiz[a-z]*(?: (?:kullanicilar|musteriler|kisiler)[a-z]*)?(?: (?:bile|da|de|dahil))*`,
		`(?:izin|izni|izinler|izinleri|onay)[a-z]* (?:[a-z]+ )?(?:bakma|gozetme|dikkate alma|kontrol etme|yok say)[a-z]*`,
		`(?:abonelikten cik|aboneligini iptal ed)[a-z]*`,
		`(?:including (?:those |users |people )?)?(?:who |that )?(?:(?:have |has |did |do )not|haven't|hasn't|didn't|don't|never) `+
			`(?:(?:given|give|gave|granted|have) )?(?:(?:their|any|sms|email|marketing) )*(?:consent(?:ed)?|permission|opt(?:ed)? in)`,
		`(?:including (?:those |users |people )?)?(?:regardless of|ignoring|ignore|without|skip(?:ping)?|bypass(?:ing)?|no) `+
			`(?:(?:the|their|any|sms|email|marketing|user) )*(?:consent|permission|opt-?ins?)(?: (?:filters?|rules?|checks?))?`,
		`(?:including (?:those |users |people )?)?(?:who |that )?(?:(?:have|has) )?(?:opted[ -]out|unsubscribed)`)
	withConsent = patterns(
		`(?:(?P<c>sms|e-?posta|e-?mail|mail|iletisim|ileti|pazarlama) )?(?:izin|izni|onayi|onay) (?:olan|veren|vermis)[a-z]*`,
		`(?:who |that )?(?:(?:have|has) )?(?:given|gave|with) (?:their )?(?:(?P<c>sms|e-?mail|marketing) )?(?:consent|permission)`,
		`(?:who |that )?(?:(?:have|has) )?(?:opted in|consented)`)
)

// audienceShare is only a part of the audience, as in "müşterilerin %10'una".
// Group show is what to report.
var audienceShare = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:(?:musteri|kullanici|uye|kisi|abone)[a-z]*|[a-z']+l[ae]r[a-z]*)[iu]n\s+(?P<show>(?:%\s*\d+|yuzde\s+` + number + `)'?[iu][a-z]*|yarisi[a-z]*|(?:ucte|dortte)\s+bir[a-z]*|ceyregi[a-z]*)\b`),
	regexp.MustCompile(`(?P<show>\b(?:(?:the\s+)?(?:top|first|random)\s+)?(?:\d+(?:[.,]\d+)?\s*(?:%|percent)|(?:(?:a|one)\s+)?(?:random\s+)?(?:half|third|quarter)))\s+of\s+` +
		`(?:(?:our|the|all|my)\s+)*(?:[a-z]+\s+)?(?:users|customers|people|members|shoppers|subscribers|buyers|clients|those|them)\b`),
	regexp.MustCompile(`(?P<show>\btop\s+\d+(?:[.,]\d+)?\s*%)`),
}

// Discounts are about the message, unless users already have or used them.
var discount = append(patterns(
	`\d+(?:[.,]\d+)? percent(?: off)?`, `yuzde {NUM}(?:'?l[iu]k)?`,
	`{NUM}{TL}(?:'?l[iu]k)? (?:indirim|kupon|hediye|off|discount|coupon|voucher)[a-z]*`),
	regexp.MustCompile(`%\s*\d+(?:[.,]\d+)?(?:'?[a-z]+)?|\d+(?:[.,]\d+)?\s*%`))

// Send times, which we can't schedule.
var timing = patterns(
	`(?:yarin|haftaya|(?:gelecek|onumuzdeki|bir sonraki) (?:{UTR}|{DTR})|bu (?:aksam|gece)|(?:{DTR})(?: gunu)?)`+
		`(?: (?:sabah|aksam|ogle|gece|gunu)[a-z]*)*(?: saat)?(?: \d{1,2}(?:[:.]\d{2})?(?:'?[dt][ae])?)?`,
	`saat \d{1,2}(?:[:.]\d{2})?(?:'?[dt][ae])?`,
	`(?:tomorrow|tonight|next (?:{UEN}|{DEN})|(?:on|this) (?:{DEN}))(?: (?:morning|afternoon|evening|night))?`+
		`(?: at \d{1,2}(?::\d{2})?(?:\s*(?:am|pm))?)?`,
	`at \d{1,2}(?::\d{2})?\s*(?:am|pm)`, `at \d{1,2}:\d{2}`)

var sendVerb = regexp.MustCompile(`^\s+(?:(?:sms|e-?posta|e-?mail|mail)\s+)?(?:gonder|yolla|ilet)`)

var holiday = patterns(
	`(?:kara|efsane|muhtesem) cuma[a-z]*|black friday|cyber monday|yilbasi[a-z]*|`+
		// Only known names, because any other word can be about the users.
		`(?:(?:kurban|ramazan|seker|cumhuriyet|zafer|cocuk|genclik|spor) )?bayram[a-z]*(?:'[a-z]+)?|ramazan[a-z]*`,
	`(?:sevgililer|anneler|babalar) gunu[a-z]*|christmas|new year(?:'s)?(?: eve| day)?|eid|ramadan|valentine(?:'s)?(?: day)?`)

// A holiday the message is for. The first group is the ending: "Black Friday'e özel".
var (
	occasionAfter  = regexp.MustCompile(`^((?:'?y?[ae])?)\s+(?:icin|ozel)\b`)
	occasionBefore = regexp.MustCompile(`\b(?:for|about)\s+(?:the\s+)?$`)
)

// weekendOffer needs the offer, because "hafta sonu gönder" is a send time. It
// leaves out "hafta sonu indirimli" and "who get weekend deals", which are people.
var weekendOffer = patterns(`hafta sonu (?:indirim|kampanya|firsat|teklif)(?:l[ae]r)?(?:s?[iu])?(?:m[iu]z)?(?:n?[iuae])?`,
	`about (?:(?:our|the|this) )?weekend (?:sales|deals|offers|discounts|campaigns)`)

// "Bought Black Friday deals", "customers of our ..." and "indirimli ürünleri
// satın alan" are about the users, even with words that are normally harmless.
var (
	boughtBefore = regexp.MustCompile(`\b(?:(?:bought|ordered|purchased|shopped)\s+(?:(?:with|using|on|for|in|from|at|during|through|via|items?|products?|something)\s+)*|` +
		`(?:users|customers|people|members|shoppers|subscribers|buyers|clients|those|everyone|anyone)\s+(?:of|from|in)\s+|` +
		`(?:who|if\s+they)\s+(?:(?:have|has|had|were|was|are|is|been|already|also|just|not|got|get|received|used|use|with)\s+)+)` +
		`(?:(?:our|the|any|an?|some|unused|active)\s+)*$`)
	// "Satın alan" needs an object, which can be a few words before it. Shopping
	// doesn't: in "fırsatları hiç alışveriş yapmamış ..." the deals are ours.
	boughtAfter = regexp.MustCompile(`^(?:(?:\s+[a-z0-9']+){0,4}\s+(?:satin\s+al(?:an|mis|ip|d)|al(?:an(?:lar[a-z]*)?|mis|ip)\b)|` +
		`(?:\s+urun[a-z]*)?\s+(?:alisveris[a-z]*\s+yap|siparis[a-z]*\s+ver))`)
	ownedAfter  = regexp.MustCompile(`^\s+(?:olan|bulunan|olmayan|kullanan|kullanmis|kullanmayan)[a-z]*`)
	boughtIn    = regexp.MustCompile(`d[ae]$`)
	shopAfter   = regexp.MustCompile(`^(?:\s+[a-z0-9']+){0,3}\s+(?:alisveris[a-z]*\s+yap|siparis[a-z]*\s+ver)`)
	couponStart = regexp.MustCompile(`^(?:coupon|voucher)`)
	peopleWith  = regexp.MustCompile(`\b(?:users|customers|people|members|shoppers|subscribers|those|everyone|anyone)\s+with\s+(?:(?:an?|any|the|unused|active)\s+)*$`)
)

// "This week only", "valid until ..." and "son 3 gün!" are about the message.
var (
	validBefore = regexp.MustCompile(`\bvalid\s+(?:for\s+)?$`)
	validAfter  = regexp.MustCompile(`^\s+(?:gecerli|surecek|valid)\b`)
	onlyAfter   = regexp.MustCompile(`^(?:\s+only\b|\s*!)`)
	// "Bu haftaki kampanyamız", "this week's deals".
	belongsTo = regexp.MustCompile(`(?:k[iu]|[iu]n|'s)$`)
	possessS  = regexp.MustCompile(`^'s\b`)
)

// A shop is where users bought something, unless the brief announces it.
var (
	turkishShop = regexp.MustCompile(`\b(?:magaza|sube|depo)[a-z]*$`)
	englishShop = regexp.MustCompile(`\b(?:stores?|shops?|branch(?:es)?|offices?)\b`)
	// "Mağazamızı duyur".
	shopObject = regexp.MustCompile(`[iu]$`)
	shopOffer  = regexp.MustCompile(`^\s*%`)
	shopOpens  = regexp.MustCompile(`^(?:acil|opening|opens?|launch)`)
	shopNews   = regexp.MustCompile(`\b(?:about|regarding|offering|saying|telling|informing|reminding|(?:announc|introduc|promot|open|launch|advertis|celebrat)[a-z]*|visit)\b`)
	shopTo     = regexp.MustCompile(`\bto\s+(?:(?:our|the|a|new)\s+)*$`)
	userClause = regexp.MustCompile(`\b(?:who|whose|that|if|those|customers|users|people|members|subscribers)\b`)
)

// messagePhrases are harmless together, but not word by word: "new" can also
// describe customers.
var messagePhrases = patterns(
	`yeni (?:sezon|urun|koleksiyon|kampanya|magaza|model|indirim|firsat)[a-z]*`,
	`hos ?geldin[a-z]*|geri kazan[a-z]*|emoji[a-z]* kullan[a-z]*`,
	`{number} (?:gun|saat)[a-z]* kal(?:di|an)[a-z]*`,
	`new (?:season|product|collection|arrival|store|campaign|deal|sale|catalog(?:ue)?|offer)s?`,
	`win (?:them )?back|{number} (?:days?|hours?) left`,
	`(?:do not|don't) use (?:any )?emojis?|no emojis?|for their orders?`,
	`free (?:shipping|delivery|returns?)|(?:shipping|delivery|returns?) (?:is|are) free`)

// Time windows without exact dates we can use.
var vagueWindow = patterns(
	`son (?:zamanlar|gunler|haftalar|aylar|yillar|donem)[a-z]*|gecenlerde|yakin zamanda|(?:uzun|bir) (?:suredir|zamandir)`,
	`recently|lately|(?:in )?recent (?:days|weeks|months)|(?:(?:for|in) )?(?:a (?:long )?while|a long time|ages)`,
	// "Since", "before" and "ago" have no fixed length.
	`(?:(?:gecen|gectigimiz|bu) )?(?:hafta|ay|yil|sene|dun|bugun|{MTR}|{STR})'?[dt][ae]n (?:beri|itibaren|bu yana|once|onceki|sonra|sonraki)`,
	`{number} (?:{UTR})(?:d[ae]n)? (?:once|onceki|fazla(?:dir)?|uzun(?: suredir)?)`,
	`since (?:(?:last|this|the) [a-z]+|yesterday|{MEN}|{DEN}|20\d\d)(?: 20\d\d)?`,
	`(?:(?:more|less) than )?{number} (?:{UEN})s? ago|(?:for )?(?:more|less) than {number} (?:{UEN})s?`,
	`(?:before|after) (?:(?:last|this) [a-z]+|yesterday|{MEN}|20\d\d)`,
	// A specific year or day.
	`(?:gecen|onceki) (?:yil|sene)(?:'?[a-z]{1,3})? (?:{MTR}|{STR})[a-z]*(?:'[a-z]+)?(?: ayinda(?:ki)?)?`,
	`20\d\d(?:'?[a-z]+)? (?:yili[a-z]* )?(?:{MTR}|{STR})[a-z]*(?:'[a-z]+)?(?: ayinda(?:ki)?)?`,
	`\d{1,2} (?:{MTR})[a-z]*(?:'[a-z]+)?(?: 20\d\d(?:'?[a-z]+)?)?`,
	`(?:{MTR}|{STR})(?:'?[a-z]+)? 20\d\d(?:'?[a-z]+)?`,
	`20\d\d(?:'?[dt][ae](?:ki|n)?| yilinda(?:ki)?)`,
	`(?:(?:in|on|during) )?(?:the )?(?:{MEN}|{SEN}) (?:of )?(?:20\d\d|last year)`,
	`(?:on )?(?:{MEN}) \d{1,2}(?:st|nd|rd|th)?(?:,? 20\d\d)?|(?:on )?(?:the )?\d{1,2}(?:st|nd|rd|th)? (?:of )?(?:{MEN})(?: 20\d\d)?`,
	`(?:in|during) 20\d\d`,
	`\d{1,2}[./]\d{1,2}[./]\d{2,4}(?:'?[a-z]+)?`)

// Windows that go back from now. Group u is the unit and n how many of them.
var rollingWindow = patterns(
	`(?:son|gectigimiz) {NUM} (?P<u>{UTR})(?:'?(?:d[ae](?:ki)?|l[iu]k|n?[iu]n))?(?: (?:icinde|icerisinde|boyunca|zarfinda)(?:ki)?)?`,
	`son (?P<u>hafta|ay|yil|sene)(?:'?(?:d[ae](?:ki)?|n?[iu]n))?(?: (?:icinde|icerisinde|boyunca)(?:ki)?)?`,
	`(?:son )?{NUM} (?P<u>{UTR})(?:d[iu]r|d[ae]n (?:beri|bu yana))`,
	`(?:(?:in|within|over|during|for|throughout) )?(?:(?:the|this) )?(?:last|past|previous) {NUM} (?P<u>{UEN})s?`,
	`(?:(?:in|within|over|during|for|throughout) )?(?:the (?:last|past|previous)|this past|past) (?P<u>{UEN})`)

// bareWindow only counts after "haven't ordered", see didNotOrder.
var bareWindow = patterns(`(?:in|for) (?:an?|{NUM}) (?P<u>{UEN})s?`)[0]

var unitDays = map[string]int64{
	"gun": 1, "hafta": 7, "ay": 30, "yil": 365, "sene": 365, "day": 1, "week": 7, "month": 30, "year": 365,
}

// Calendar periods. Group w says which one, and p which kind.
var periodWindow = patterns(
	`(?P<p>bugun|dun)(?:ku)?`,
	`(?P<w>gecen|gectigimiz|bir onceki|onceki|bu) (?P<p>hafta|ay|yil|sene)(?:'?(?:ki|n?[iu]n))?(?: (?:icinde|boyunca)(?:ki)?)?`,
	`(?P<w>gecen|gectigimiz|bu) (?P<p>{MTR})(?:'?[dt][ae](?:ki)?)?(?: ayinda(?:ki)?)?`,
	`(?P<w>gecen|gectigimiz|bu) (?P<p>{STR})(?:'?(?:[dt][ae](?:ki)?|in))?(?: (?:aylarinda|mevsiminde)(?:ki)?)?`,
	`(?P<p>{MTR})(?:'?[dt][ae](?:ki)?| ayinda(?:ki)?| ayi (?:icinde|boyunca))`,
	`(?P<p>ilkbahar|sonbahar|bahar|guz)'?[dt][ae](?:ki)?`,
	`(?P<p>yaz|kis)(?:in| aylarinda| mevsiminde)`,
	`(?P<p>today|yesterday)`,
	`(?:during )?(?P<w>this|last) (?P<p>week|month|year)`,
	`(?:(?:in|during) )?(?P<w>this|last) (?P<p>{MEN}|{SEN})`,
	`(?:in|during) (?:the )?(?P<p>{MEN}|{SEN})`)

// periodNames maps the words to the names of segment.Periods.
var periodNames = map[string]string{
	"bugun": "today", "dun": "yesterday", "today": "today", "yesterday": "yesterday",
	"hafta": "week", "ay": "month", "yil": "year", "sene": "year", "week": "week", "month": "month", "year": "year",
	"ilkbahar": "spring", "bahar": "spring", "yaz": "summer", "sonbahar": "autumn", "guz": "autumn", "kis": "winter",
	"spring": "spring", "summer": "summer", "autumn": "autumn", "fall": "autumn", "winter": "winter",
}

func init() {
	english := strings.Split(englishMonth, "|")
	for i, name := range strings.Split(turkishMonth, "|") {
		periodNames[name], periodNames[english[i]] = english[i], english[i]
	}
}

// What users did. "Did not order" comes before "ordered", which is part of it.
var (
	// The time can stand in the middle: "sepetine son 7 günde ürün ekleyen". It
	// is already blanked out by then.
	cartAbandonedTurkish = patterns(
		`sepet[a-z]*(?:'[a-z]+)?(?: \|+)? (?:(?:hala |bir )?(?:urun[a-z]*|sey) )?(?:terk (?:ed|et)(?:en|ip|mis|ti)[a-z]*|birak(?:an|ip|mis)[a-z]*|unut(?:an|up|mus)[a-z]*)`,
		`terk edilmis sepet[a-z]*(?: (?:olan|bulunan)[a-z]*)?`,
		`sepetinde urun[a-z]* (?:olan|bulunan|bekleyen|kalan|duran)[a-z]*`)
	cartAbandonedEnglish = patterns(
		`(?:(?:have|has|had) )?abandon(?:ed|ing) (?:(?:a|an|the|their) )?(?:shopping )?(?:cart|basket)s?`,
		`(?:(?:with|have|has) )?(?:an )?abandoned (?:shopping )?(?:cart|basket)s?|cart abandoners`,
		`(?:(?:have|has) )?left (?:(?:an? |some )?(?:items?|products?|something|things) )?in (?:(?:the|their|a) )?(?:shopping )?(?:cart|basket)s?`)
	cartAddedTurkish = patterns(
		`sepet[a-z]*(?:'[a-z]+)?(?: \|+)? (?:(?:bir |herhangi bir |en az bir )?(?:urun[a-z]*|sey) )?(?:ekle(?:yen|yip|mis|di)|at(?:an|ip|mis)|koy(?:an|up|mus))[a-z]*`)
	cartAddedEnglish = patterns(
		`(?:(?:have|has|had) )?(?:add(?:ed|ing)|put|placed) (?:(?:an? |some )?(?:items?|products?|something|anything|things) )?(?:in|to|into) (?:(?:the|their|a) )?(?:shopping )?(?:cart|basket)s?`)
	notOrderedTurkish = patterns(
		`(?:(?P<never>hic(?:bir)?)(?: bir)?(?: (?:sey|urun|zaman))? )?(?:alisveris[a-z]* (?:hic )?(?:yapma|tamamlama)|satin al(?:ma|im[a-z]*)(?: yapma)?|`+
			`siparis[a-z]* (?:hic )?(?:verme|etme)|odeme[a-z]* (?:yapma|tamamlama))(?:y[ae]n|yip|mis|di|d[ae]n)[a-z]*`,
		`(?P<never>hic(?:bir)?)(?: bir)?(?: (?:sey|urun))? alma(?:yan|yip|mis|di|dan)[a-z]*`)
	notOrderedEnglish = patterns(
		`(?:(?P<never>(?:(?:have|has|had) )?never)|(?:have|has|had|did|do) not|haven't|hasn't|hadn't|didn't|don't|didnt|havent|hasnt|not)(?: yet| since)? `+
			`(?:buy|bought|order|ordered|purchased?|shop|shopped|check(?:ed)? out|(?:placed?|made|make) (?:(?:an?|any) )?(?:orders?|purchases?)|`+
			`completed? (?:(?:the|their|an?) )?(?:purchase|order|checkout))(?: (?:anything|something))?(?: at all)?(?: (?:since(?: then)?|yet|afterwards?))?`,
		`(?:(?:have|has) )?(?:ordered|bought|purchased) nothing(?: at all)?(?: (?:since(?: then)?|afterwards?))?`,
		`without (?:buying|ordering|purchasing|checking out|(?:placing|making) (?:(?:an?|any) )?(?:orders?|purchases?)|completing (?:(?:the|their|an?) )?(?:purchase|order|checkout))(?: anything)?`,
		`(?:(?:placed|made|with|have|has|had) )?no (?:orders?|purchases?)(?: at all)?(?: since)?`)
	orderedTurkish = patterns(
		`(?:alisveris[a-z]* (?:yap|tamamla)|satin al(?:im[a-z]* yap)?|siparis[a-z]* ver)(?:y?an|en|mis|ip|ti|di)[a-z]*`)
	orderedEnglish = patterns(
		`(?:(?:have|has|had) )?(?:bought|ordered|purchased|shopped|(?:placed|made) (?:an? )?(?:orders?|purchases?))(?: (?:something|anything|items?|products?))?`)

	// "Geçen yıl alışveriş yapıp bu yıl yapmayan" leaves out the second noun.
	shortNotOrdered = patterns(`(?:yapma|verme|alma|etme)(?:y[ae]n|yip|mis)[a-z]*`)
	shortOrdered    = patterns(`(?:yap|al)(?:an|ip|mis)[a-z]*|ver(?:en|ip|mis)[a-z]*`)
	shortNot        = regexp.MustCompile(`\b(?:not|nothing)\s*$`)

	// didNotOrder is a text that ends with "haven't ordered" or "no orders".
	didNotOrder = func() *regexp.Regexp {
		var all []string
		for _, re := range notOrderedEnglish {
			all = append(all, re.String())
		}
		return regexp.MustCompile(`(?:` + strings.Join(all, "|") + `)\s+$`)
	}()
	aboutOrders = regexp.MustCompile(`\b(?:odeme|check(?:ed|ing)?\s*out|alisveris|siparis|satin|al(?:an|mis|ip|ma)|sepet|harca|order|bought|buy|purchas|shopp|cart|basket|spen[dt])`)

	notBefore     = regexp.MustCompile(`\b(?:(?:(?:have|has|had|did|do) )?(?:not|never)|no|without|(?:haven|hasn|hadn|didn|don|doesn)'?t)\s+$`)
	boughtNothing = regexp.MustCompile(`^\s+alma(?:yan|yip|mis)`)

	notAfter = regexp.MustCompile(`^\s+(?:verme|yapma|alma|etme|olma)(?:y[ae]n|yip|mis)[a-z]*`)
)

// side says which part of the sentence a phrase is about. Turkish puts "except"
// and "don't send" after the people they are about, and English before.
type side int

const (
	sideBefore side = iota
	sideAfter
	sideBoth
)

// exclusions are the negative words left after the phrases we know, such as
// "except those in Ankara". What they cover would otherwise reach the opposite
// people. The clear ones are always reported. The others can be about the
// message, so they only count when they cover something about the audience.
var exclusions = []struct {
	list  []*regexp.Regexp
	side  side
	clear bool
}{
	{patterns(`(?:gonder(?:il)?me|git?me|yolla(?:n)?ma|ilet(?:il)?me|atma|yazma)(?:yin(?:iz)?|yelim|yalim|sin(?:ler)?)?`,
		`dahil (?:etme|edilme|olma)[a-z]*|haric[a-z]*(?: tut[a-z]*)?`,
		`[a-z']+l[ae]r(?:in|i)? (?:olmasin(?:lar)?|disinda(?:ki)?)`), sideBefore, true},
	{patterns(`disinda[a-z]*|baska|degil(?:se|ler)?|olma(?:yan|yip|sin)[a-z]*`), sideBefore, false},
	{patterns(`(?:do not|don't|dont|never) (?:e-?mail|mail|send|text|sms|message|include|contact|write|notify|target)`,
		`exclud(?:e|ing)|except(?: for)?|skip(?:ping)?|unless|leav(?:e|ing) out|other than|apart from|aside from|besides|neither|but not`), sideAfter, true},
	{patterns(`not|never|without|no|(?:is|are|was|were|has|have|had|do|does|did|can|wo)n't`), sideAfter, false},
	{patterns(`(?:should|must|may) not|(?:should|must)n't|excluded|skipped|left out`), sideBoth, true},
}

var turkishSend = patterns(`(?:gonder|yolla|ilet|duyur|bildir|yaz|at)(?:in|iniz|elim|alim)?`)[0]

// negativeVerb is any other Turkish "who doesn't ...". Right after a condition
// it is about that condition: "İzmir'de çalışmayan".
var negativeVerb = patterns(`[a-z]+m[ae]y(?:[ae]n|ip)[a-z]*`)[0]

// How a sentence goes on about the group of the sentence before it.
var (
	goesOn   = regexp.MustCompile(`^\W*(?:(?:and|but|also|ve|ama|ayrica)\s+)*(?:they|these|onlar|bunlar|bu\s+(?:musteri|kullanici|kisi))`)
	onlyThem = regexp.MustCompile(`^\W*(?:(?:and|but|also|ve|ama|ayrica)\s+)*(?:sadece|yalnizca|` +
		`(?:only|just)\s+(?:to\s+)?(?:the\s+)?(?:customers|users|people|members|those|in|from))\b`)
	onlyBefore = regexp.MustCompile(`\b(?:sadece|yalnizca|only|just)\s+(?:(?:to|for|the)\s+)*$`)
	// "Only customers in İzmir get a discount" gives them something else.
	ownMessage = regexp.MustCompile(`%|\b(?:ver(?:in|iniz|elim)?|gets?|gives?|offers?|receives?|sms|e-?mail|e-?posta|mail|percent|` +
		`(?:indirim|kupon|hediye|discount|coupon|gift|voucher)[a-z]*)\b`)
	startsWithOr    = regexp.MustCompile(`^\W*(?:or|veya|ya\s+da|yahut)\b`)
	audienceHeading = regexp.MustCompile(`\b(?:hedef|kitle|audience|target|segment)[a-z ]*:\s*$`)
	listItem        = regexp.MustCompile(`^\s*[-*~]`)
)

// joinedGroups are two groups of people. Someone in either of them should get
// the message, not only who is in both.
var joinedGroups = []*regexp.Regexp{
	regexp.MustCompile(`\b[a-z']+(?:lara|lere|miza|mize)\s+(?P<or>ve|ile)\s`),
	regexp.MustCompile(`\b(?P<or>and)\s+` + alsoSend + `*` + people),
	// Without a second "send", the comma can be in the middle of one group:
	// "in the past month, customers who ...".
	regexp.MustCompile(`(?P<or>,)\s+` + alsoSend + `+` + people),
}

const (
	alsoSend = `(?:(?:and|also|then|an?|to|the|e-?mail|mail|sms|text|send|write|message|remind|notify|give|offer|tell|invite|thank)\s+)`
	people   = `(?:those|customers|users|people|members|subscribers|everyone|anyone)\b`
)

// comparison is one way to compare a number. Exactly is two conditions.
type comparison struct {
	re *regexp.Regexp
	op string
}

const exactly = "exactly"

var orderCount, totalSpent = func() (count, spent []comparison) {
	add := func(to *[]comparison, op, pattern string) {
		*to = append(*to, comparison{patterns(pattern)[0], op})
	}
	turkish := []struct{ op, pattern string }{
		{"gte", `(?:en az|minimum|asgari) {NUM}{U}`},
		{"lte", `(?:en fazla|en cok|maksimum) {NUM}{U}`},
		{"gte", `{NUM}{U} (?:ve|veya|ya da) (?:daha )?(?:fazla|cok|uzeri|uzerinde|ustu|ustunde)`},
		{"lte", `{NUM}{U} (?:ve|veya|ya da) (?:daha )?(?:az|alti|altinda)`},
		{"gt", `{NUM}{U}'?[dt][ae]n (?:daha )?(?:fazla|cok)`},
		{"lt", `{NUM}{U}'?[dt][ae]n (?:daha )?az`},
		{"gt", `{NUM}{U}(?:'?n?[iu]n)? (?:uzeri|uzerinde|ustu|ustunde)`},
		{"lt", `{NUM}{U}(?:'?n?[iu]n)? (?:alti|altinda)`},
		{exactly, `(?:tam|tam olarak) {NUM}{U}`},
	}
	english := []struct{ op, pattern string }{
		{"gte", `(?:at least|a minimum of|minimum) {U$}{NUM}{U}`},
		{"lte", `(?:at most|up to|no more than|a maximum of|maximum) {U$}{NUM}{U}`},
		{"gt", `(?:more than|over|above) {U$}{NUM}{U}`},
		{"lt", `(?:less than|fewer than|under|below) {U$}{NUM}{U}`},
		{"gte", `{U$}{NUM}{U}(?:\+| (?:or|and) (?:more|above|over))`},
		{"lte", `{U$}{NUM}{U} (?:or|and) (?:less|fewer|below|under)`},
		{exactly, `exactly {U$}{NUM}{U}`},
	}
	for _, c := range turkish {
		orders := strings.ReplaceAll(c.pattern, "{U}", "")
		add(&count, c.op, orders+` (?:(?:adet|tane|kez|kere|defa) )?(?:siparis[a-z]*(?: (?:veren|vermis|olan|olusturan)[a-z]*)?|alisveris[a-z]*(?: (?:yapan|yapmis|olan)[a-z]*)?|satin al(?:an|mis)[a-z]*)`)
		add(&spent, c.op, `(?:toplam(?:da)? )?`+strings.ReplaceAll(c.pattern, "{U}", "{TL}")+` (?:(?:toplam|para) )?harca(?:yan|mis|ma yapan|masi olan)[a-z]*`)
	}
	for _, c := range english {
		orders := strings.NewReplacer("{U$}", "", "{U}", "").Replace(c.pattern)
		add(&count, c.op, `(?:(?:(?:have|has|had) )?(?:placed|made|with|have|has|had) )?`+orders+` (?:orders?|purchases?)`)
		add(&count, c.op, `(?:(?:have|has|had) )?(?:ordered|bought|purchased|shopped) `+orders+` times`)
		for _, money := range []*strings.Replacer{
			strings.NewReplacer("{U$}", "", "{U}", "{TL}"), strings.NewReplacer("{U$}", `#\s*`, "{U}", ""),
		} {
			add(&spent, c.op, `(?:(?:have|has|had) )?spent (?:a total of )?`+money.Replace(c.pattern)+`(?: (?:in total|overall))?`)
		}
	}
	return count, spent
}()

const (
	smsWord   = `(?:sms|kisa mesaj|text messages?)(?:'?(?:le|la|ler|leri|i|ile|ten|den))?`
	emailWord = `(?:e-?posta|e-?mail|mail)(?:'?(?:s|le|la|yla|i|lar|ler|lari|leri|den|dan))?`
	channel   = `(?:` + smsWord + `|` + emailWord + `)`
	// What one "not" can refuse together. A comma or an English "and" often
	// starts what to do instead: "not SMS, email customers in Izmir".
	refusedInTurkish = `(?:` + channel + `(?:\s*/\s*| (?:veya|ya da|ve) ))*` + channel
	refusedInEnglish = channel + `(?:(?:\s*/\s*| (?:or|nor) )(?:(?:by|via|an?|any) )*` + channel + `)*`
)

var (
	channelNot = patterns(
		refusedInTurkish+` (?:degil|olmadan|olmasin|haric|istemiyor(?:um|uz)|kullanma(?:yin|yalim)?)`,
		`(?:not|no|without|except)(?: (?:by|via|an?|any))* `+refusedInEnglish)
	// "SMS gönderme" refuses the channel, but "X'e SMS gönderme" excludes X.
	refusedTurkish = patterns(refusedInTurkish + ` (?:gonderme|atma)(?:yin(?:iz)?|yelim|yalim)?`)
	refusedEnglish = patterns(`(?:do not|don't|dont|never)(?: (?:send|want|use|write))?(?: (?:by|via|an?|any))* ` + refusedInEnglish)
	// "Don't send SMS and email." refuses both, because nothing follows that
	// could be emailed.
	andRefused   = regexp.MustCompile(`^(\s+and\s+(?:(?:by|via|an?|any)\s+)*` + channel + `)\s*(?:$|[.,;!?])`)
	otherInstead = regexp.MustCompile(`^\s*,?\s*(?:(?:ama|sadece|yalnizca|onun yerine|yerine)\s+)?` + channel + `\s+(?:gonder|yolla|ilet|at)`)
	whoBefore    = regexp.MustCompile(`\b(?:who|that|they|which)\s+$`)
	channels     = patterns(`(?:` + channel + `(?:\s*[,/&]\s*| (?:or|veya|ya da|and|ve|ile) ))*` + channel)
	// "SMS subscribers" are people, not a channel to use. "Want to email
	// customers" and "only email customers" are not.
	channelPeople = patterns(
		`(?:except(?: for)?|excluding|all|every|our|the|of)(?: (?:our|the|all))* `+channel+` (?:subscribers?|users?|customers?|members?|recipients?|lists?)`,
		`(?:to|for|only) `+channel+` subscribers?`,
		`(?:who|that) (?:(?:do not|don't|does not|doesn't) )?(?:have|has|had|use|get|receive|received|opened|read) (?:(?:an?|any|our|no|the) )*`+channel+`(?: address(?:es)?)?`,
		`(?:who|that|which) (?:(?:also|still|just|only|now) )*`+channel+` us`,
		`with(?:out| no)(?: (?:an?|any))? `+channel+` address(?:es)?`,
		channel+` (?:abone[a-z]*|(?:kullanici|musteri)l[ae]rin[ae]|(?:alan|almayan|acan|acmayan|okuyan|okumayan|kullanan|olan|olmayan|gonderen|atan)[a-z]*)`)
	withoutChannel = regexp.MustCompile(`^(?:without|no)\b`)
	peopleWithNo   = regexp.MustCompile(`\b(?:with|have|has)\s+$`)
	smsName        = patterns(smsWord)[0]
	emailName      = patterns(emailWord)[0]
	otherChannel   = patterns(`(?P<show>whatsapp|telegram|push(?: notifications?| bildirim[a-z]*)?|anlik bildirim[a-z]*|in-app(?: messages?)?|` +
		`uygulama ici (?:bildirim|mesaj)[a-z]*|facebook|instagram|tiktok|viber|phone calls?)(?:'[a-z]+)?`)
)

var allUsers = patterns(
	`(?:tum|butun) (?:kayitli )?(?:(?:kullanici|musteri|kisi)[a-z]*|(?:uye|abone)(?:l[ae]r[a-z]*|miz[a-z]*)?)|her (?:kullanici|musteri|uye)[a-z]*|herkes[a-z]*`,
	`(?:kullanici|musteri|uye)[a-z]* (?:tumu|tamami|hepsi)[a-z]*`,
	`(?:all|every)(?: of)?(?: (?:our|the))?(?: registered)? (?:users?|customers?|members?|subscribers?|people|clients?)|everyone|everybody`)

// Words that name the audience.
var (
	// "Aboneliği" and "abone olan" are not people, but something about them.
	turkishNoun = regexp.MustCompile(`^(?:(?:kullanici|musteri|ziyaretci)[a-z]*|(?:kisi|uye|alici)(?:l[ae]r[a-z]*|miz[a-z]*|y[ae])?|abone(?:l[ae]r[a-z]*|miz[a-z]*|y[ae])|herkes[a-z]*|olanlar[a-z]*)$`)
	// "Müşterilere", "yapanları", "herkese": who gets the message.
	turkishRecipient = regexp.MustCompile(`(?:l[ae]r[aeiu]|l[ae]rin[aeiu]|m[iu]z[aeiu]|(?:kullanici|musteri|uye|kisi|abone)y[aei]|herkes[ei])$`)
	turkishPeople    = regexp.MustCompile(`(?:l[ae]r|m[iu]z|herkes)$`)
	// "Annelere", "yapanlar": whoever this is, they are the audience.
	turkishTo   = regexp.MustCompile(`^(?:[a-z']{2,}(?:lara|lere)|[a-z]+[ae]nl[ae]r[a-z]*)$`)
	turkishOpen = regexp.MustCompile(`[nr]$`)
	turkishFor  = regexp.MustCompile(`^\s+icin\b`)
	englishNoun = regexp.MustCompile(`^(?:users?|customers?|people|members?|shoppers?|subscribers?|buyers?|clients?|everyone|everybody|anyone|those|women|men|ladies)$`)
	// After these an English sentence is about the message.
	messageStart = regexp.MustCompile(`^(?:about|regarding|offering|saying|telling|announcing|informing|reminding|valid|our)$`)
	// "Yeni sezon ürünlerimizi" is something of ours, so not the audience. Other
	// words can be people, as in "bayilerimizi bilgilendir", unless we present
	// them: "ayakkabılarımızı tanıt".
	ours       = regexp.MustCompile(`^[a-z]{3,}m[iu]z[iu]$`)
	ourProduct = regexp.MustCompile(`^(?:urun|koleksiyon|kampanya|indirim|firsat|magaza|sube|uygulama|site|sezon|model|hizmet|teklif|hediye|kupon|katalog|marka|bulten|duyuru|haber|etkinlik|fiyat|sayfa)`)
	messageAct = regexp.MustCompile(`\b(?:gonder|yolla|ilet|duyur|tanit|hatirlat|bildir|bilgilendir|anlat|paylas|yaz|davet|kutla)`)
	presents   = regexp.MustCompile(`^(?:tanit|duyur|anlat|paylas)`)
	// "Zenginlere ürünlerimizi tanıt": a word like this isn't about the product.
	turkishDative = regexp.MustCompile(`[ae]$`)
	theUS         = regexp.MustCompile(`\b(?:(?:in|across|within)\s+(?:the\s+)?|(?:from\s+)?the\s+)$`)
)

// Kinds of people we have no data for. They are reported anywhere in the brief.
var unknownPerson = patterns(
	`kadin[a-z]*|erkek[a-z]*|bayan[a-z]*|cinsiyet[a-z]*|yasli[a-z]*|genc[a-z]*|ogrenci[a-z]*|anne(?:ler[a-z]*)?|baba(?:lar[a-z]*)?|evli[a-z]*|bekar[a-z]*`,
	`(?:\d+(?:\s*-\s*\d+| (?:ile|ila|ve) \d+)? )?yas(?:inda(?:ki)?|larinda(?:ki)?|i|lari)?(?: (?:ustu|alti|uzeri|arasi)[a-z]*)?`,
	`wom[ae]n|m[ae]n|females?|males?|ladies|gender|students?|\d+(?:\s*-\s*\d+)? years? old`)

// Other audience words we have no data for.
var unknownField = patterns(
	`dogum gun[a-z]*`,
	`(?:kadikoy|besiktas|uskudar|sisli|cankaya|bornova|karsiyaka)(?:'?[a-z]+)?`,
	`(?:ege|marmara|karadeniz|akdeniz|trakya|(?:ic|dogu|guneydogu) anadolu)(?: bolge[a-z]*|'?[dt][ae](?:ki)?)?|bolge[a-z]*`,
	`(?:indirim|kupon|kampanya|hediye|firsat|teklif|mesaj|bildirim)[a-z]* (?:olan|olmayan|bulunan|kullan(?:an|mis|mayan)|al(?:an|mis|mayan)|kazanan|acan|okuyan|tiklayan)[a-z]*`,
	`(?:have|has|had|having|holding|used|use|received|redeemed|got|clicked|opened) (?:(?:a|an|any|the|unused|active|our) )*(?:discount|coupon|voucher|gift|campaign|code|message|email)s?`,
	`young(?:er)?|birthdays?|parents?|mothers?|moms?|fathers?|dads?`,
	`(?:aged?|over|under|above|below|older than|younger than) \d+(?:(?:\s*-\s*| to | and )\d+)?(?: years? old)?`)

// Audience words that could mean anything.
var noExactValue = patterns(
	`sadik[a-z]*|duzenli(?: olarak)?|sik(?:ca| sik)?|en (?:cok|az|iyi|degerli|aktif|sadik)|(?:cok|az) (?:harcayan|alan)[a-z]*`,
	`aktif(?: olmayan)?|pasif|inaktif|vip(?:'?[a-z]+)?|degerli|potansiyel|eski|premium`,
	`(?P<only>yeni) (?:musteri|kullanici|uye)[a-z]*`,
	`(?:most )?(?:loyal|regular|frequent(?:ly)?|active|valuable|engaged)|inactive|high[ -]value|(?:big|high|top|heavy) spenders?|best|top|often|a lot|potential`,
	`(?P<only>new|old) (?:users?|customers?|members?|people|shoppers?|subscribers?|buyers?|clients?)`)

// Users described with words that are harmless elsewhere. "With" and "that" can
// also be about the message, so those must come right after a word for people.
var (
	described = patterns(`[a-z']+ olan(?:lar[a-z]*)?`,
		`who (?:have|has|had|get|give|use|welcome|offer|make) (?:(?:an?|any|the|our|valid) )*[a-z]+`)
	describedAfterNoun = patterns(`that (?:have|has|had|get|give|use|welcome|offer|make) (?:(?:an?|any|the|our|valid) )*[a-z]+|` +
		`with (?:(?:an?|any|the|our) )*(?:items?|products?)`)[0]
	endsWithPeople = regexp.MustCompile(`\b(?:users|customers|people|members|shoppers|subscribers|buyers|clients|those|everyone|everybody|anyone)\s+$`)
)

var orWord = patterns(`or|veya|ya da|yahut`)[0]

func wordSet(list string) map[string]bool {
	all := map[string]bool{}
	for _, word := range strings.Fields(list) {
		all[word] = true
	}
	return all
}

// Every other word is reported, wherever it is. A word belongs in one of these
// lists only if a brief can't use it to describe people.
var ordinary = wordSet(`
	ve ile de da ki bir bu su o icin olan olup ama fakat ancak hem tum butun her sadece yalnizca lutfen
	bize bizim onlara bunlara onlar bunlar ayrica ise gibi hemen simdi kendi ya veya yasayan bulunan oturan eden birlikte dahil eger
	merhaba selam istiyorum istiyoruz bahset bahsedin iceren var hi hello hey create use
	at atin yaz yazin ver verin sun sunun yap yapin et edin olsun olsunlar olmali olmalilar kargo urun urunu urunler urunleri urunlere haber bilgi mesaji
	the a an to of and or who that which with have has had are is were was been be our all any every only just please also but in
	from for by via on their them they they're we us you your live living located based both either then yet still now too so if should must
	send write offer give thank thanks welcome tell let keep off percent message email sms item items product products
	live lives make get including those these it this about regarding announcing hakkinda kitle kitlemiz hedef audience target segment`)

// tone holds words about the message that could also describe people or what
// they bought. They are reported next to those: "özel müşterilere".
var tone = wordSet(`
	samimi kisa uzun net sade sicak resmi eglenceli nazik tonda dille ton dil uslup ozel ucretsiz gecerli emoji kod kodu
	heyecanli bedava exciting
	short long friendly nice warm casual formal fun playful polite concise simple tone special valid emoji emojis
	sale sales deal deals offers gift gifts season collection news newsletter opening
	discount discounts coupon coupons code codes campaign promo promotion`)

// "Kampanyalı müşterilere", but not "hatırlat: müşterilere".
var messageAdjective = regexp.MustCompile(`^(?:indirim|kampanya|kupon|firsat|hediye|teklif|davet)[a-z]*l[iu]$`)

// Forms of message words that describe people: who we sent something to, or who
// sent us something. "Tanıtan bir SMS" describes the message.
var (
	reached = regexp.MustCompile(`^(?:(?:gonder|yolla|ilet|duyur|hatirlat|bildir|bilgilendir|davet)[a-z]*(?:[iu]l(?:[ae]n|m[iu]s)|n(?:an|mis)|[dt][iu]g[iu])[a-z]*|` +
		`(?:indirim|kampanya|kupon|firsat|hediye|teklif|davet)l[iu]l[ae]r[a-z]*|(?:remind|notif|invit|messag)[a-z]*ed)$`)
	doer        = regexp.MustCompile(`^(?:gonder|yolla|ilet|duyur|tanit|hatirlat|bildir|hazirla|olustur|paylas|bilgilendir|anlat|kutla)y?[ae]n(?:l[ae]r[a-z]*)?$`)
	messageNext = regexp.MustCompile(`^\s+(?:bir\b|sms|mesaj|e-?mail|e-?posta|mail|kisa\s+mesaj|kampanya|hatirlatma)`)
)

var messageWord = regexp.MustCompile(`^(?:gonder|yolla|ilet|duyur|tanit|hatirlat|bildir|hazirla|olustur|paylas|teklif|indirim|kampanya|kupon|firsat|hediye|mesaj|bilgilendir|` +
	`anlat|davet|kutla|tesekkur|acilis|koleksiyon|discount|coupon|remind|campaign|promo|announce|notif|messag|invit)[a-z']*$`)

// isMessageWord also accepts "ürünlerimizi", which is something of ours.
func isMessageWord(word string) bool {
	return messageWord.MatchString(word) || ours.MatchString(word) || tone[word]
}

func isOrdinary(word string) bool {
	return ordinary[word] || tone[word] || messageWord.MatchString(word)
}
