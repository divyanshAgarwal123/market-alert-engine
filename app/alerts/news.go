package alerts

import (
	"crypto/rand"
	bolt "go.etcd.io/bbolt"
	"maps"
	"slices"
	"time"
)

type NewsItem struct {
	ID    string    `json:"id"`
	Time  time.Time `json:"published_at"`
	Title string    `json:"title"`
}

func (e *Engine) NewsSymbols() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return slices.Sorted(maps.Keys(e.newsRules))
}

func saveAlert(tx *bolt.Tx, user string, alert Alert) error {
	bucket, err := tx.Bucket(alertBucket).CreateBucketIfNotExists([]byte(user))
	if err != nil {
		return err
	}
	key := append(detectedKey(alert.DetectedAt), alert.ID...)
	return putJSON(bucket, key, alert)
}

// A provider item may be returned on many polls. Store its receipt in the same
// transaction as the alert so a process crash cannot repeat or lose a delivery.
func (e *Engine) DeliverNews(symbol string, items []NewsItem) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	rules := e.newsRules[symbol]
	if len(items) == 0 || len(rules) == 0 {
		return nil
	}
	count := 0
	err := e.db.Update(func(tx *bolt.Tx) error {
		for id, r := range rules {
			for _, item := range items {
				if item.ID == "" || item.Time.Before(r.Created) {
					continue
				}
				receipts, err := tx.Bucket(newsBucket).CreateBucketIfNotExists([]byte(id))
				if err != nil {
					return err
				}
				key := []byte(symbol + "\x00" + item.ID)
				if receipts.Get(key) != nil {
					continue
				}
				a := Alert{ID: rand.Text(), RuleID: id, Symbol: symbol, TriggeredAt: item.Time.UTC(), DetectedAt: time.Now().UTC().Truncate(time.Microsecond), Values: map[string]float64{}, News: &item}
				if err := saveAlert(tx, r.User, a); err != nil {
					return err
				}
				if err := receipts.Put(key, []byte{1}); err != nil {
					return err
				}
				count++
			}
		}
		return nil
	})
	if err == nil {
		e.fired.Add(uint64(count))
	}
	return err
}
