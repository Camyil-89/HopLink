package cascade

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"hoplink/internal/hoplink/log"
)

const maxSourceBytes = 16 << 20

var sourceClient = &http.Client{Timeout: 45 * time.Second}

func sourceLogName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "invalid-source"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

func validateSourceURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("invalid rules source URL")
	}
	return nil
}

// ParseSourceRules detects Amnezia JSON, JSON string arrays, and plain lists.
// Remote plain hostnames are domain rules, never implicit regular expressions.
func ParseSourceRules(data []byte) ([]string, error) {
	text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	var values []string
	if strings.HasPrefix(text, "[") {
		var entries []json.RawMessage
		if err := json.Unmarshal([]byte(text), &entries); err != nil {
			return nil, fmt.Errorf("invalid source JSON: %w", err)
		}
		for i, entry := range entries {
			var value string
			if json.Unmarshal(entry, &value) == nil {
				values = append(values, value)
				continue
			}
			var item struct {
				Hostname *string `json:"hostname"`
				IP       string  `json:"ip"`
			}
			if err := json.Unmarshal(entry, &item); err != nil || item.Hostname == nil {
				return nil, fmt.Errorf("unsupported JSON entry %d: expected string or Amnezia hostname", i+1)
			}
			values = append(values, *item.Hostname)
			if item.IP != "" {
				// Amnezia stores resolved IPs separately from hostnames.
				for _, ip := range strings.Split(item.IP, ",") {
					ip = strings.TrimSpace(ip)
					if _, err := netip.ParseAddr(ip); err != nil {
						return nil, fmt.Errorf("invalid Amnezia IP in entry %d", i+1)
					}
					values = append(values, "ip:"+ip)
				}
			}
		}
	} else {
		if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "<") {
			return nil, fmt.Errorf("unsupported rules source format")
		}
		values = strings.Split(text, "\n")
	}
	rules := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, value := range values {
		value = normalizeRuleLine(value)
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		rule := value
		if _, err := netip.ParseAddr(value); err == nil {
			rule = "ip:" + value
		} else if _, err := netip.ParsePrefix(value); err == nil {
			rule = "ip:" + value
		} else if !strings.HasPrefix(value, "domain:") && !strings.HasPrefix(value, "full:") && !strings.HasPrefix(value, "keyword:") && !strings.HasPrefix(value, "ip:") {
			if !validSourceDomain(value) {
				return nil, fmt.Errorf("unsupported source rule %q", value)
			}
			rule = "domain:" + value
		}
		if _, err := LoadPatternsFromText(rule); err != nil {
			return nil, err
		}
		if !seen[rule] {
			seen[rule] = true
			rules = append(rules, rule)
		}
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("rules source is empty")
	}
	return rules, nil
}

func validSourceDomain(value string) bool {
	if len(value) > 253 {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func fetchSource(ctx context.Context, raw string) ([]string, error) {
	if err := validateSourceURL(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := sourceClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rules source HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSourceBytes {
		return nil, fmt.Errorf("rules source exceeds 16 MiB")
	}
	return ParseSourceRules(data)
}

func loadSourcePatterns(ctx context.Context, text, cacheBase string, allowCache bool) (Matcher, error) {
	var rules []string
	pending := false
	for _, line := range strings.Split(text, "\n") {
		line = normalizeRuleLine(line)
		if !strings.HasPrefix(line, "https://") && !strings.HasPrefix(line, "http://") {
			rules = append(rules, line)
			continue
		}
		if err := validateSourceURL(line); err != nil {
			return Matcher{}, err
		}
		cachePath := fmt.Sprintf("%s.source-%x.cache", cacheBase, sha256.Sum256([]byte(line)))
		source := sourceLogName(line)
		started := time.Now()
		log.Infof("[CASCADE_RULES_DOWNLOAD] source=%s downloading", source)
		fetched, err := fetchSource(ctx, line)
		if err != nil {
			if !allowCache {
				return Matcher{}, fmt.Errorf("download rules source %s: %w", source, err)
			}
			pending = true
			cached, readErr := os.ReadFile(cachePath)
			if readErr != nil {
				log.Warnf("[CASCADE_RULES_PENDING] source=%s rules=0 no cached copy; continuing without this source; retry_in=1m: %v", source, err)
				continue
			}
			fetched, readErr = ParseSourceRules(cached)
			if readErr != nil {
				log.Warnf("[CASCADE_RULES_PENDING] source=%s rules=0 invalid cache; continuing without this source; retry_in=1m: %v", source, readErr)
				continue
			}
			log.Warnf("[CASCADE_RULES_CACHE] source=%s rules=%d using cached rules; retry_in=1m: %v", source, len(fetched), err)
		} else {
			contents := []byte(strings.Join(fetched, "\n"))
			previous, readErr := os.ReadFile(cachePath)
			status := "updated"
			if readErr == nil && string(previous) == string(contents) {
				status = "unchanged"
			}
			log.Infof("[CASCADE_RULES_DOWNLOADED] source=%s rules=%d status=%s elapsed=%s", source, len(fetched), status, time.Since(started).Round(time.Millisecond))
			// Replace only complete, validated cache contents.
			tmp := cachePath + ".tmp"
			if writeErr := os.WriteFile(tmp, contents, 0600); writeErr == nil {
				if renameErr := os.Rename(tmp, cachePath); renameErr != nil {
					_ = os.Remove(tmp)
					log.Warnf("[CASCADE_RULES_CACHE_WRITE] source=%s cannot save cache: %v", source, renameErr)
				}
			} else {
				log.Warnf("[CASCADE_RULES_CACHE_WRITE] source=%s cannot save cache: %v", source, writeErr)
			}
		}
		rules = append(rules, fetched...)
	}
	matcher, err := compilePatterns(rules)
	matcher.pendingSources = pending
	return matcher, err
}

func refreshPatternsFile(ctx context.Context, path string) (Matcher, error) {
	if strings.TrimSpace(path) == "" {
		return Matcher{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Matcher{}, err
	}
	return loadSourcePatterns(ctx, string(data), path, false)
}

func (r *entryRouter) refreshSources(ctx context.Context, domainFile, sniFile string, interval time.Duration) {
	retry := min(interval, time.Minute)
	delay := interval
	p := r.patterns.Load()
	if p.domainPatterns.pendingSources || p.sniPatterns.pendingSources {
		delay = retry
	}
	log.Infof("[CASCADE_RULES_READY] rules=%d refresh_interval=%s next_check=%s", p.domainPatterns.RuleCount()+p.sniPatterns.RuleCount(), interval, time.Now().Add(delay).UTC().Format(time.RFC3339))
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			domain, err := refreshPatternsFile(ctx, domainFile)
			var sni Matcher
			if err == nil {
				sni, err = refreshPatternsFile(ctx, sniFile)
			}
			if err != nil {
				p := r.patterns.Load()
				log.Warnf("[CASCADE_RULES_REFRESH_FAILED] active_rules=%d retry_in=%s keeping previous rules: %v", p.domainPatterns.RuleCount()+p.sniPatterns.RuleCount(), retry, err)
				timer.Reset(retry)
				continue
			}
			r.patterns.Store(&routePatterns{domain, sni})
			log.Infof("[CASCADE_RULES_REFRESH] applied rules=%d next_check=%s", domain.RuleCount()+sni.RuleCount(), time.Now().Add(interval).UTC().Format(time.RFC3339))
			timer.Reset(interval)
		}
	}
}

// ValidateRuleSources checks a URL-only list without network access.
func ValidateRuleSources(text string) error {
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := validateSourceURL(line); err != nil {
			return fmt.Errorf("rules source line %d: %w", i+1, err)
		}
	}
	return nil
}
