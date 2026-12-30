def passed($package; $required):
  [.[] | select(.Package == $package)] as $events
  | all($required[];
      . as $name
      | any($events[]; .Test == $name and .Action == "run")
        and any($events[]; .Test == $name and .Action == "pass")
    )
    and any($events[]; (.Test // "") == "" and .Action == "pass")
    and all($events[]; .Action != "skip" and .Action != "fail");

# Only top-level names belong in go test -run. Check critical descendants
# independently so a passing parent cannot hide a removed scenario.
[
  "TestPostgresIntegrationIncidentProjectionCAS/monitoring_instance",
  "TestPostgresIntegrationIncidentProjectionCAS/target",
  "TestPostgresIntegrationRecordPlatformExpiredTakeoverFencesStaleFinalizers/outbox_sent_finalization",
  "TestPostgresIntegrationIncidentProjectionDoubleConflict/persistent",
  "TestPostgresIntegrationIncidentProjectionDoubleConflict/transient",
  "TestPostgresIntegrationIncidentProjectionCASConcurrentStaleWriter/monitoring_instance",
  "TestPostgresIntegrationIncidentProjectionCASConcurrentStaleWriter/target"
] as $subtests
| passed("houfeng/internal/center/store"; $anchors + $subtests)
  and passed("houfeng/internal/center/agentupgrade"; $upgrades)
