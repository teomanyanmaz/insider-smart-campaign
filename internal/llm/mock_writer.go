package llm

import (
	"context"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"time"

	"insider-campaign/internal/campaign"
)

// WriteTexts fills a template in the language of the brief. It only looks at
// the audience rule and at a discount in the brief, and ignores the problems,
// because it always gives the same answer.
func (m Mock) WriteTexts(ctx context.Context, request campaign.TextRequest, send func([]byte) error) error {
	brief := newText(request.Brief).folded
	language := &english
	if isTurkish(request.Brief, brief) {
		language = &turkish
	}
	offer := ""
	if percent := offeredDiscount(brief); percent != "" {
		offer = strings.ReplaceAll(language.offer, "{percent}", percent)
	}
	fill := strings.NewReplacer(" {offer}", offer)
	template := language.template(request)

	type email struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	var answer struct {
		SMS      *string `json:"sms,omitzero"`
		Email    *email  `json:"email,omitzero"`
		Fallback string  `json:"first_name_fallback"`
	}
	answer.Fallback = language.fallback
	if request.Wanted.SMS {
		answer.SMS = new(fill.Replace(template.sms))
	}
	if request.Wanted.Email {
		answer.Email = &email{template.subject, fill.Replace(template.body)}
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	for piece := range slices.Chunk([]rune(string(data)), pieceLength) {
		if err := m.wait(ctx); err != nil {
			return err
		}
		if err := send([]byte(string(piece))); err != nil {
			return err
		}
	}
	return nil
}

const pieceLength = 12

func (m Mock) wait(ctx context.Context) error {
	if m.Delay > 0 {
		select {
		case <-time.After(m.Delay):
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

type template struct{ sms, subject, body string }

type language struct {
	fallback, offer string
	// abandoned, lapsed and buyers fit the rule field of the same meaning.
	abandoned, lapsed, buyers, anyone template
}

func (l *language) template(request campaign.TextRequest) template {
	switch {
	case request.Rule.Uses("abandoned_cart"):
		return l.abandoned
	case request.Rule.Uses("not_purchased"):
		return l.lapsed
	case request.Rule.Uses("purchased"):
		return l.buyers
	}
	return l.anyone
}

var turkish = language{
	fallback: "değerli müşterimiz",
	offer:    " %{percent} indirim fırsatını kaçırma!",
	abandoned: template{
		sms:     "Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor. {offer}",
		subject: "{{first_name}}, sepetini unutma",
		body:    "Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. {offer}\n\nAlışverişini istediğin zaman tamamlayabilirsin.\n\nSevgiler",
	},
	lapsed: template{
		sms:     "Merhaba {{first_name}}, seni özledik. Yeniden görüşmek isteriz. {offer}",
		subject: "{{first_name}}, seni özledik",
		body:    "Merhaba {{first_name}},\n\nBir süredir görüşemedik ve seni özledik. {offer}\n\nSeni yeniden aramızda görmek isteriz.\n\nSevgiler",
	},
	buyers: template{
		sms:     "Merhaba {{first_name}}, bizi tercih ettiğin için teşekkürler. {offer}",
		subject: "{{first_name}}, teşekkür ederiz",
		body:    "Merhaba {{first_name}},\n\nAlışverişinde bizi tercih ettiğin için teşekkürler. {offer}\n\nYeniden görüşmek dileğiyle,\n\nSevgiler",
	},
	anyone: template{
		sms:     "Merhaba {{first_name}}, seni aramızda görmekten mutluyuz. {offer}",
		subject: "{{first_name}}, sana bir mesajımız var",
		body:    "Merhaba {{first_name}},\n\nSeni aramızda görmekten mutluyuz. {offer}\n\nYakında görüşmek dileğiyle,\n\nSevgiler",
	},
}

var english = language{
	fallback: "there",
	offer:    " Don't miss {percent}% off!",
	abandoned: template{
		sms:     "Hi {{first_name}}, the items in your cart are waiting for you. {offer}",
		subject: "Hi {{first_name}}, don't forget your cart",
		body:    "Hi {{first_name}},\n\nThe items in your cart are still waiting for you. {offer}\n\nYou can finish your order whenever you like.\n\nBest wishes",
	},
	lapsed: template{
		sms:     "Hi {{first_name}}, we miss you and would love to see you again. {offer}",
		subject: "Hi {{first_name}}, we miss you",
		body:    "Hi {{first_name}},\n\nIt has been a while and we miss you. {offer}\n\nWe would love to see you again.\n\nBest wishes",
	},
	buyers: template{
		sms:     "Hi {{first_name}}, thank you for shopping with us. {offer}",
		subject: "Hi {{first_name}}, thank you",
		body:    "Hi {{first_name}},\n\nThank you for shopping with us. {offer}\n\nWe hope to see you again soon.\n\nBest wishes",
	},
	anyone: template{
		sms:     "Hi {{first_name}}, we are happy to have you with us. {offer}",
		subject: "Hi {{first_name}}, a message for you",
		body:    "Hi {{first_name}},\n\nWe are happy to have you with us. {offer}\n\nSee you soon.\n\nBest wishes",
	},
}

// Words that are common in briefs of one language and rare in the other.
var (
	turkishWords = regexp.MustCompile(`\b(?:ve|ile|icin|gonder[a-z]*|musteri[a-z]*|kullanici[a-z]*|kisi[a-z]*|uye[a-z]*|indirim[a-z]*|son|gun(?:de)?|ay|olan[a-z]*|tum|bir|yaz|hatirlat[a-z]*|sepet[a-z]*|alisveris[a-z]*|siparis[a-z]*|duyur[a-z]*|yeni)\b`)
	englishWords = regexp.MustCompile(`\b(?:the|and|to|who|of|send|write|customers?|users?|people|members|everyone|with|for|our|last|days?|months?|off|discount|remind|tell|offer|cart|orders?|new)\b`)
)

// isTurkish doesn't trust Turkish letters alone, because English briefs can
// have cities such as "İstanbul".
func isTurkish(brief, folded string) bool {
	tr, en := len(turkishWords.FindAllString(folded, -1)), len(englishWords.FindAllString(folded, -1))
	return tr > en || tr == en && strings.ContainsAny(brief, "çğıöşüÇĞİÖŞÜ")
}

const (
	percentNumber = `(\d{1,3}(?:[.,]\d{1,2})?)`
	percentage    = `(?:%\s*` + percentNumber + `|` + percentNumber + `\s*%|yuzde\s+` + percentNumber + `|` + percentNumber + `\s+percent)`
	discountWord  = `(?:indirim(?:i|imiz|imizi|ini)?|iskonto|kupon(?:u|umuz|umuzu)?|off|discounts?|coupons?|vouchers?)\b`
)

// A percentage belongs to a discount only when it stands next to the word, so
// "müşterilerin %10'una indirim gönder" has none.
var (
	discountAfter  = regexp.MustCompile(percentage + `(?:'?l[iu]k)?\s+(?:(?:ozel|ek|ekstra|extra|special|welcome)\s+)?` + discountWord)
	discountBefore = regexp.MustCompile(discountWord + `(?:\s+(?:of|orani|code|kodu))?\s*:?\s*` + percentage + `(?:[^a-z'%\d-]|$)`)

	// The start of a range, a limit as in "up to 50%", a discount users already
	// had, or one that has ended or must not be mentioned.
	notOffered = regexp.MustCompile(`[\d%.,-]$|(?:[\d%]\s*-|\b(?:up to|at least|at most|over|under|en az|en fazla|en cok)` +
		`|\b(?:used|redeemed|received|got|had|claimed)(?: (?:a|an|the|our|their))?` +
		`|\b(?:no|without|(?:don't|do not|never) (?:mention|offer|write|promise|include|give))(?: [a-z]+){0,3})\s*$`)
	notOfferedAfter = regexp.MustCompile(`^\s*(?:(?:kullan|al[ad]|kazan|yararlan|faydalan)[a-z]*|(?:[a-z]+\s+){0,2}(?:verme|yok|yazma|bahsetme|soyleme|deme|olmasin|belirtme)\b` +
		`|(?:[a-z]+\s+){0,2}(?:ended|expired|(?:is|are|was)(?: now| already)? over|bitti|doldu|sona erdi))`)
)

// offeredDiscount returns the percentage of the discount in a folded brief. It
// is empty when it is not clear, because a wrong promise is worse than none.
func offeredDiscount(brief string) string {
	offered := ""
	for _, re := range []*regexp.Regexp{discountAfter, discountBefore} {
		for _, at := range re.FindAllStringSubmatchIndex(brief, -1) {
			if notOffered.MatchString(brief[:at[0]]) || notOfferedAfter.MatchString(brief[at[1]:]) {
				continue
			}
			for i := 2; i < len(at); i += 2 {
				if at[i] < 0 {
					continue
				}
				number := brief[at[i]:at[i+1]]
				if offered != "" && offered != number {
					return ""
				}
				offered = number
			}
		}
	}
	return offered
}
