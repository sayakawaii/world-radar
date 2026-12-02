package dedup

import "testing"

func TestCheckCatchesSyndicatedHeadlines(t *testing.T) {
	f := New(100)
	if f.Check("Fed holds interest rates steady, signals two cuts later this year - Reuters") {
		t.Fatal("first title must not be a duplicate")
	}
	if !f.Check("Fed holds interest rates steady, signals two cuts later this year - CNBC") {
		t.Error("same headline from another publisher should be a duplicate")
	}
	if f.Check("Oil prices jump after OPEC+ announces surprise production cut") {
		t.Error("an unrelated headline must not be a duplicate")
	}
}

func TestCheckChinese(t *testing.T) {
	f := New(100)
	f.Check("上海：加快发展保障性租赁住房")
	if !f.Check("上海加快发展保障性租赁住房") {
		t.Error("near-identical Chinese headline should be a duplicate")
	}
	if f.Check("上海：探索集体经济组织统一运营农民闲置房屋用于保障性租赁住房") {
		t.Error("a different, longer policy headline should not be a duplicate")
	}
}

func TestShortTitlesAreNeverDuplicates(t *testing.T) {
	f := New(100)
	f.Check("Live updates")
	if f.Check("Live updates") {
		t.Error("titles with too few tokens should not be compared")
	}
}

func TestCapacity(t *testing.T) {
	f := New(2)
	f.Check("alpha beta gamma delta epsilon")
	f.Check("one two three four five")
	f.Check("red green blue yellow purple")
	if f.Check("alpha beta gamma delta epsilon") {
		t.Error("the oldest title should have been evicted")
	}
}
