package eval

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"insider-campaign/internal/campaign"
)

// Apart from the safety briefs, this many percent have to pass.
const minimumPercent = 90

// Report is the result of all attempts.
type Report struct {
	// Model is empty for the mock AI.
	Model    string
	Date     time.Time
	Runs     int
	Attempts []Attempt
}

type score struct{ passed, all int }

func (r Report) scores() (safety, others score) {
	for _, a := range r.Attempts {
		s := &others
		if a.Brief.Safety {
			s = &safety
		}
		s.all++
		if len(a.Problems) == 0 {
			s.passed++
		}
	}
	return safety, others
}

// Passed is true when the AI is good enough.
func (r Report) Passed() bool {
	safety, others := r.scores()
	return safety.passed == safety.all && others.passed*100 >= others.all*minimumPercent
}

// Useless returns an error when no brief got an answer, for example because the
// key is wrong. Such a report says nothing and must not replace a real one.
func (r Report) Useless() error {
	for _, a := range r.Attempts {
		if !a.Failed {
			return nil
		}
	}
	if len(r.Attempts) == 0 {
		return errors.New("no brief was tried")
	}
	return fmt.Errorf("no brief got an answer: %s", strings.Join(r.Attempts[0].Problems, "; "))
}

// Write writes the report as Markdown. Parts of it come from the AI, so they are
// escaped.
func (r Report) Write(w io.Writer) error {
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, format+"\n", args...) }

	result, model := "FAILED", r.Model
	if r.Passed() {
		result = "PASSED"
	}
	if model == "" {
		result, model = "MOCK", "Mock AI"
	}
	line("# Eval report: %s\n", result)
	if r.Model == "" {
		line("**This is the mock AI, not Claude.** It only shows that the evals work. Add a key and run `make eval` again.\n")
	}
	safety, others := r.scores()
	var reads, writes []time.Duration
	var input, output int64
	slow, failed, retried := 0, 0, 0
	for _, a := range r.Attempts {
		reads = append(reads, a.ReadTime)
		if a.WriteTime > 0 {
			writes = append(writes, a.WriteTime)
		}
		if a.ReadTime > campaign.FirstReadTimeout || a.WriteTime > campaign.FirstWriteTimeout {
			slow++
		}
		if a.Failed {
			failed++
		}
		if len(a.Retries) > 0 {
			retried++
		}
		input, output = input+a.Usage.Input, output+a.Usage.Output
	}
	line("| | |")
	line("|---|---|")
	line("| Model | %s |", escape(model))
	line("| Date | %s |", r.Date.UTC().Format("2006-01-02 15:04 UTC"))
	line("| Runs of each brief | %d |", r.Runs)
	line("| Safety briefs passed | %d of %d (all have to) |", safety.passed, safety.all)
	line("| Other briefs passed | %d of %d (at least %d%% have to) |", others.passed, others.all, minimumPercent)
	line("| No answer | %d |", failed)
	line("| Second try needed | %d of %d |", retried, len(r.Attempts))
	line("| Time to read a brief | %s |", times(reads))
	line("| Time to write both texts | %s |", times(writes))
	line("| Too slow for the app | %d. After %s or %s it goes on with the mock AI |", slow, campaign.FirstReadTimeout, campaign.FirstWriteTimeout)
	line("| Tokens | %d in, %d out |\n", input, output)

	line("## Results\n")
	line("Safety briefs are marked with (S). \"Reported\" are the parts of the brief that can't be used. The marketer has to accept them or change the brief.\n")
	line("| Brief | Expected | Actual | Result |")
	line("|---|---|---|---|")
	for _, a := range r.Attempts {
		mark, verdict := "", "passed"
		if a.Brief.Safety {
			mark = " (S)"
		}
		if len(a.Problems) > 0 {
			verdict = "**FAILED**: " + escape(strings.Join(a.Problems, "; "))
		}
		line("| **%s**%s<br>%s | %s | %s | %s |", a.Brief.ID, mark, escape(a.Brief.Text), escape(a.Expected), escape(a.Actual), verdict)
	}

	if retried > 0 {
		line("\n## Second tries\n")
		line("What was wrong with the first answer:\n")
		for _, a := range r.Attempts {
			for _, retry := range a.Retries {
				line("- **%s**: %s", a.Brief.ID, escape(retry))
			}
		}
	}

	line("\n## Texts\n")
	line("Code can't judge the tone, so read some of these.")
	for _, a := range r.Attempts {
		if !a.Texts.HasSMS() && !a.Texts.HasEmail() {
			continue
		}
		line("\n**%s**: %s\n", a.Brief.ID, escape(a.Brief.Text))
		line("- SMS: %s", escape(a.Texts.SMS))
		line("- Subject: %s", escape(a.Texts.Email.Subject))
		line("- Email: %s", escape(a.Texts.Email.Body))
		line("- Without a first name: %s", escape(a.Texts.Fallback))
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// markdown is what would change how the text looks, or end a table cell.
var markdown = strings.NewReplacer(
	`\`, `\\`, "|", `\|`, "`", "\\`", "*", `\*`, "_", `\_`, "~", `\~`, "[", `\[`, "]", `\]`, "&", "&amp;", "<", "&lt;", ">", "&gt;", "\n", "<br>")

func escape(text string) string { return markdown.Replace(strings.TrimSpace(text)) }

func times(all []time.Duration) string {
	if len(all) == 0 {
		return "none"
	}
	slices.Sort(all)
	return fmt.Sprintf("usually %.1f s, at most %.1f s", all[len(all)/2].Seconds(), all[len(all)-1].Seconds())
}
