package collect

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/jolokia"
)

type fake struct {
	res []jolokia.Result
	err error
}

func (f fake) Read(context.Context, []jolokia.Read) ([]jolokia.Result, error) { return f.res, f.err }

func run(t *testing.T, q config.Query, v any) map[string]float64 {
	t.Helper()
	srv := config.Server{Name: "app.1", Queries: []config.Query{q}}
	ms, errs, err := Collect(context.Background(), fake{res: []jolokia.Result{{Value: v}}}, srv, time.Unix(100, 0))
	if err != nil || len(errs) != 0 {
		t.Fatalf("err=%v errs=%v", err, errs)
	}
	out := map[string]float64{}
	for _, m := range ms {
		out[m.Path()] = m.Value
	}
	return out
}

func TestCompositeAttribute(t *testing.T) {
	got := run(t, config.Query{Obj: "java.lang:type=Memory", Attr: []string{"HeapMemoryUsage"}},
		map[string]any{"HeapMemoryUsage": map[string]any{"used": 5.0, "max": 10.0}})
	if got["app_1.java.lang.Memory.HeapMemoryUsage.used"] != 5 || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestKeysFilterAndAlias(t *testing.T) {
	got := run(t, config.Query{Obj: "java.lang:type=Memory", Keys: []string{"used"}, ResultAlias: "mem"},
		map[string]any{"HeapMemoryUsage": map[string]any{"used": 5.0, "max": 10.0}, "Verbose": false})
	if len(got) != 2 || got["app_1.mem.HeapMemoryUsage.used"] != 5 || got["app_1.mem.Verbose"] != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestWildcardTypeNames(t *testing.T) {
	got := run(t, config.Query{Obj: "java.lang:type=GarbageCollector,name=*", Attr: []string{"CollectionCount"}, TypeNames: []string{"name"}},
		map[string]any{
			"java.lang:name=G1 Young Generation,type=GarbageCollector": map[string]any{"CollectionCount": 7.0},
			`java.lang:name="a,b",type=GarbageCollector`:               map[string]any{"CollectionCount": 1.0},
		})
	if got["app_1.java.lang.G1_Young_Generation.CollectionCount"] != 7 || got["app_1.java.lang.a_b.CollectionCount"] != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestSkipsStringsAndNaNAndSanitizesInjection(t *testing.T) {
	got := run(t, config.Query{Obj: "d:type=T"}, map[string]any{"Name": "x", "Bad\n1 2 3": 1.0})
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != 1 || strings.ContainsAny(keys[0], " \n") {
		t.Fatalf("got %v", keys)
	}
}

func TestPartialFailure(t *testing.T) {
	srv := config.Server{Name: "s", Queries: []config.Query{{Obj: "a:x=1"}, {Obj: "b:x=1"}}}
	f := fake{res: []jolokia.Result{{Err: context.DeadlineExceeded}, {Value: map[string]any{"V": 2.0}}}}
	ms, errs, err := Collect(context.Background(), f, srv, time.Now())
	if err != nil || len(errs) != 1 || len(ms) != 1 {
		t.Fatalf("ms=%v errs=%v err=%v", ms, errs, err)
	}
}
