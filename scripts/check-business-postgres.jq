# Only top-level names belong in go test -run. Check critical descendants
# independently so a passing parent cannot hide a removed scenario.
[
  "TestPostgresIntegrationIncidentProjectionDoubleConflict/persistent",
  "TestPostgresIntegrationIncidentProjectionDoubleConflict/transient",
  "TestPostgresIntegrationIncidentProjectionCASConcurrentStaleWriter/monitoring_instance",
  "TestPostgresIntegrationIncidentProjectionCASConcurrentStaleWriter/target"
] as $subtests
| [.[] | select(.Package == "houfeng/internal/center/store")] as $events
| all(($anchors + $subtests)[];
    . as $name
    | any($events[]; .Test == $name and .Action == "run")
      and any($events[]; .Test == $name and .Action == "pass")
  )
  and any($events[]; (.Test // "") == "" and .Action == "pass")
  and all($events[]; .Action != "skip" and .Action != "fail")
