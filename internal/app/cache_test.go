package app

import (
	"testing"
	"time"
)

func TestRouteCacheSetGetInvalidate(t *testing.T) {
	a := &App{}
	a.CacheSet(CacheKeyCandidatePrefix+"m", []int{1}, time.Minute)
	a.CacheSet(CacheKeyChannelKeysPrefix+"1", []int{2}, time.Minute)

	if v, ok := a.CacheGet(CacheKeyCandidatePrefix + "m"); !ok {
		t.Fatal("expected candidate cache hit")
	} else if got, ok := v.([]int); !ok || len(got) != 1 || got[0] != 1 {
		t.Fatalf("unexpected candidate cache value: %#v", v)
	}

	a.InvalidateRouteCache()
	if _, ok := a.CacheGet(CacheKeyCandidatePrefix + "m"); ok {
		t.Fatal("candidate cache should be invalidated")
	}
	if _, ok := a.CacheGet(CacheKeyChannelKeysPrefix + "1"); ok {
		t.Fatal("channel key cache should be invalidated")
	}
}

func TestRouteCacheExpires(t *testing.T) {
	a := &App{}
	a.CacheSet("k", "v", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if _, ok := a.CacheGet("k"); ok {
		t.Fatal("expected cache entry to expire")
	}
}
