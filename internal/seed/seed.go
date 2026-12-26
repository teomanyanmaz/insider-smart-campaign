// Package seed generates the fake users the app works with. The same call always
// gives the same users, so audiences can be compared between machines.
package seed

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"insider-campaign/internal/segment"
)

// UserCount is how many users Users returns.
const UserCount = 5000

const (
	maxAgeDays      = 3 * 365
	maxCartIdleDays = 90
	longNameEvery   = 1000
	// Long names all go to one city, so other audiences don't hit the length
	// limits by surprise.
	longNameCity = "Ankara"
)

// User is one fake customer with their shopping history. FirstName, Email and
// Phone are empty for a few users, as in a real customer list. Consent is
// independent of that, so some users allow a channel they have no address for.
type User struct {
	ID                       int64
	FirstName, LastName      string
	Email, Phone, City       string
	SMSConsent, EmailConsent bool
	CreatedAt                time.Time
	CartAdds                 []time.Time
	Orders                   []Order
}

// Order is one purchase. TotalPrice is in hundredths of a TL, so sums are exact.
type Order struct {
	TotalPrice int64
	OrderedAt  time.Time
}

var firstNames = []string{
	"Ahmet", "Ali", "Ayşe", "Barış", "Begüm", "Berk", "Büşra", "Can", "Cem", "Çağla", "Çınar", "Deniz", "Derya", "Ebru",
	"Ece", "Elif", "Emre", "Esra", "Fatma", "Furkan", "Gizem", "Gökhan", "Gül", "Hakan", "Hüseyin", "Irmak", "Işıl",
	"İbrahim", "İpek", "İrem", "Kaan", "Kerem", "Mehmet", "Melis", "Mert", "Murat", "Mustafa", "Nazlı", "Oğuz", "Onur",
	"Ömer", "Özge", "Pınar", "Selin", "Serkan", "Sıla", "Şebnem", "Şule", "Tuğçe", "Tuna", "Umut", "Ümit", "Yağmur",
	"Yasemin", "Yiğit", "Zeynep",
}

var lastNames = []string{
	"Acar", "Akın", "Aksoy", "Arslan", "Aslan", "Avcı", "Aydın", "Bulut", "Can", "Çelik", "Çetin", "Demir", "Doğan",
	"Erdoğan", "Güler", "Güneş", "Işık", "İnce", "Kaplan", "Kara", "Kaya", "Kılıç", "Koç", "Korkmaz", "Kurt", "Öz",
	"Özdemir", "Özkan", "Öztürk", "Polat", "Şahin", "Şen", "Şimşek", "Taş", "Tekin", "Ünal", "Yavuz", "Yıldırım",
	"Yıldız", "Yılmaz",
}

var longFirstNames = []string{
	"Ayşe Nur Fatma Zehra Gülsüm Hatice Şerife Emine",
	"Muhammed Abdurrahman Selahaddin Eyyübi Kağan",
	"Şehrazat Gülbahar Nilüfer Mihrimah Işılay",
	"Abdülkadir Nureddin Şemsettin Çağrıbey",
	"Ümmügülsüm Müzeyyen Pakize Döndü Hanife",
}

// The remaining percent is spread evenly over all provinces.
var cityPercent = []struct {
	city    string
	percent int
}{
	{"İstanbul", 30}, {"Ankara", 12}, {"İzmir", 10}, {"Bursa", 6}, {"Antalya", 5}, {"Adana", 3}, {"Konya", 3},
	{"Gaziantep", 3}, {"Kocaeli", 3}, {"Mersin", 2},
}

var toASCII = strings.NewReplacer(
	"ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u",
	"Ç", "c", "Ğ", "g", "I", "i", "İ", "i", "Ö", "o", "Ş", "s", "Ü", "u", " ", ".",
)

// Users returns the fake users. Every date is before now, at a fixed distance
// from it.
func Users(now time.Time) []User {
	r := rand.New(rand.NewPCG(2026, 1230))
	users := make([]User, UserCount)
	for i := range users {
		users[i] = user(r, now, i)
	}
	return users
}

func user(r *rand.Rand, now time.Time, i int) User {
	u := User{
		ID:           int64(i + 1),
		FirstName:    pick(r, firstNames),
		LastName:     pick(r, lastNames),
		City:         city(r),
		Phone:        fmt.Sprintf("+90500%07d", i+1),
		SMSConsent:   r.IntN(100) < 70,
		EmailConsent: r.IntN(100) < 80,
	}
	noFirstName, noPhone, noEmail := r.IntN(100) < 1, r.IntN(100) < 3, r.IntN(100) < 2
	if noFirstName {
		u.FirstName = ""
	}
	if i%longNameEvery == longNameEvery-1 {
		u.FirstName = longFirstNames[i/longNameEvery%len(longFirstNames)]
		u.City = longNameCity
	}
	if noPhone {
		u.Phone = ""
	}
	if !noEmail {
		name := strings.TrimSpace(u.FirstName + " " + u.LastName)
		u.Email = fmt.Sprintf("%s.%d@example.com", strings.ToLower(toASCII.Replace(name)), u.ID)
	}

	age := between(r, 24*time.Hour, maxAgeDays*24*time.Hour)
	u.CreatedAt = now.Add(-age)

	// A third never ordered. The rest ordered 1 to 10 times, mostly a few.
	if r.IntN(3) > 0 {
		for range 1 + min(r.IntN(10), r.IntN(10)) {
			ordered := now.Add(-between(r, time.Minute, age-3*time.Hour))
			u.CartAdds = append(u.CartAdds, ordered.Add(-between(r, time.Minute, 2*time.Hour)))
			u.Orders = append(u.Orders, Order{TotalPrice: price(r), OrderedAt: ordered})
		}
	}
	// Many leave something in the cart. Some of them ordered after that.
	if r.IntN(100) < 45 {
		idle := between(r, time.Minute, min(age, maxCartIdleDays*24*time.Hour))
		u.CartAdds = append(u.CartAdds, now.Add(-idle))
	}
	return u
}

func pick(r *rand.Rand, from []string) string {
	return from[r.IntN(len(from))]
}

func city(r *rand.Rand) string {
	n := r.IntN(100)
	for _, c := range cityPercent {
		if n < c.percent {
			return c.city
		}
		n -= c.percent
	}
	return pick(r, segment.Cities)
}

// between returns a duration in whole seconds, from low up to but not including high.
func between(r *rand.Rand, low, high time.Duration) time.Duration {
	return low + time.Duration(r.Int64N(int64((high-low)/time.Second)))*time.Second
}

// price returns 50.00 to 3049.99 TL, with cheap orders more likely.
func price(r *rand.Rand) int64 {
	return 5000 + min(r.Int64N(300000), r.Int64N(300000))
}
