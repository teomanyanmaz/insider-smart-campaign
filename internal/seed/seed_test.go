package seed

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"insider-campaign/internal/segment"
)

var now = time.Date(2026, 12, 26, 9, 30, 0, 0, time.UTC)

func TestUsersAreTheSameEveryTime(t *testing.T) {
	first := Users(now)
	if !reflect.DeepEqual(first, Users(now)) {
		t.Fatal("two calls gave different users")
	}

	// Seeding on another day moves the dates and changes nothing else.
	const later = 10 * 24 * time.Hour
	moved := Users(now.Add(later))
	for i := range moved {
		u := &moved[i]
		u.CreatedAt = u.CreatedAt.Add(-later)
		for j := range u.CartAdds {
			u.CartAdds[j] = u.CartAdds[j].Add(-later)
		}
		for j := range u.Orders {
			u.Orders[j].OrderedAt = u.Orders[j].OrderedAt.Add(-later)
		}
	}
	if !reflect.DeepEqual(first, moved) {
		t.Error("seeding later changed more than the dates")
	}
}

func TestUsersAreValid(t *testing.T) {
	users := Users(now)
	if len(users) != UserCount {
		t.Fatalf("got %d users, want %d", len(users), UserCount)
	}
	emails, phones := map[string]bool{}, map[string]bool{}
	for i, u := range users {
		if u.ID != int64(i+1) {
			t.Fatalf("user %d has ID %d", i, u.ID)
		}
		if u.Phone != "" {
			if phones[u.Phone] || !strings.HasPrefix(u.Phone, "+90500") {
				t.Errorf("user %d has a repeated or invalid phone %q", u.ID, u.Phone)
			}
			phones[u.Phone] = true
		}
		if u.Email != "" {
			ascii := len(u.Email) == utf8.RuneCountInString(u.Email)
			if emails[u.Email] || !ascii || strings.HasPrefix(u.Email, ".") || !strings.HasSuffix(u.Email, "@example.com") {
				t.Errorf("user %d has a repeated or invalid email %q", u.ID, u.Email)
			}
			emails[u.Email] = true
		}
		if u.LastName == "" {
			t.Errorf("user %d has no last name", u.ID)
		}
		if !slices.Contains(segment.Cities, u.City) {
			t.Errorf("unknown city %q", u.City)
		}
		if !u.CreatedAt.Before(now) {
			t.Errorf("user %d is created in the future", u.ID)
		}
		for _, at := range u.CartAdds {
			if at.Before(u.CreatedAt) || !at.Before(now) {
				t.Errorf("user %d has a cart add at %s", u.ID, at)
			}
		}
		for _, o := range u.Orders {
			if o.OrderedAt.Before(u.CreatedAt) || !o.OrderedAt.Before(now) || o.TotalPrice <= 0 {
				t.Errorf("user %d has order %+v", u.ID, o)
			}
		}
	}
}

// Later steps need each of these groups to exist.
func TestUsersCoverTheCases(t *testing.T) {
	groups := map[string]int{}
	for _, u := range Users(now) {
		switch {
		case u.SMSConsent && u.EmailConsent:
			groups["consent: both"]++
		case u.SMSConsent:
			groups["consent: only sms"]++
		case u.EmailConsent:
			groups["consent: only email"]++
		default:
			groups["consent: none"]++
		}
		if u.Phone == "" && u.SMSConsent {
			groups["sms consent without a phone"]++
		}
		if u.Email == "" && u.EmailConsent {
			groups["email consent without an email"]++
		}
		if u.FirstName == "" {
			groups["empty first name"]++
		}
		if strings.ContainsAny(u.FirstName, "çğışöüÇĞİŞÖÜ") {
			groups["turkish characters"]++
		}
		if utf8.RuneCountInString(u.FirstName) >= 35 {
			groups["long name"]++
			if u.City != longNameCity {
				t.Errorf("long name in %s", u.City)
			}
		}
		if len(u.CartAdds) == 0 && len(u.Orders) == 0 {
			groups["no history"]++
		}
		if u.City == "İstanbul" && abandonedCart(u) {
			groups["İstanbul with an abandoned cart"]++
		}
	}
	for name, atLeast := range map[string]int{
		"consent: both": 100, "consent: only sms": 100, "consent: only email": 100, "consent: none": 100,
		"sms consent without a phone": 20, "email consent without an email": 20, "empty first name": 20,
		"turkish characters": 500, "long name": 5, "no history": 100, "İstanbul with an abandoned cart": 50,
	} {
		if groups[name] < atLeast {
			t.Errorf("%s: %d users, want at least %d", name, groups[name], atLeast)
		}
	}
}

// A few users miss a detail. If many did, every audience would look too small.
func TestOnlyAFewDetailsAreMissing(t *testing.T) {
	missing := map[string]int{}
	for _, u := range Users(now) {
		for name, value := range map[string]string{"phone": u.Phone, "email": u.Email, "first name": u.FirstName} {
			if value == "" {
				missing[name]++
			}
		}
	}
	for name, limits := range map[string][2]int{"phone": {100, 200}, "email": {60, 140}, "first name": {20, 80}} {
		if n := missing[name]; n < limits[0] || n > limits[1] {
			t.Errorf("%d users have no %s, want %d to %d", n, name, limits[0], limits[1])
		}
	}
}

func abandonedCart(u User) bool {
	return slices.ContainsFunc(u.CartAdds, func(added time.Time) bool {
		return added.After(now.Add(-30*24*time.Hour)) &&
			!slices.ContainsFunc(u.Orders, func(o Order) bool { return !o.OrderedAt.Before(added) })
	})
}
