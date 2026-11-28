package aireuse

import "testing"

func TestNormalizeAndEligibility(t *testing.T) {
	if ContentHash("Join  my\tGROUP  for free USDT now please") != ContentHash("join my group for free usdt now please") {
		t.Fatal("whitespace and case variants should share a hash")
	}
	if ContentHash("buy now") == ContentHash("buy later") {
		t.Fatal("different texts must not share a hash")
	}
	if Eligible("好的，收到") {
		t.Fatal("a short reply must not reuse a verdict")
	}
	if !Eligible("阿里云 腾讯云 AWS 国际站账户代开 代充 折扣稳定 企业认证") {
		t.Fatal("a long advert should reuse a verdict")
	}
}
