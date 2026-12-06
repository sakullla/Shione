package control

import "testing"

func BenchmarkList3000Rules(b *testing.B) {
	store, err := OpenStore(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { store.Close() })
	_, err = store.db.Exec(`INSERT INTO users(id, name, role, created_at) VALUES ('owner','owner','admin',0);
		WITH RECURSIVE numbers(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM numbers WHERE n<3000)
		INSERT INTO rules(id,owner_id,name,filter_json,items_json,backends_json,params_json,created_at,updated_at)
		SELECT 'rule-'||n,'owner','Rule '||n,'{"include":["HK"]}','["latency"]','["local"]','{}',n,n FROM numbers`)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		rules, err := store.listRules("owner", false, "")
		if err != nil || len(rules) != 3000 {
			b.Fatalf("got %d rules, err=%v", len(rules), err)
		}
	}
}
