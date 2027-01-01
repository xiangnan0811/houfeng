# Changelog

## Unreleased

### Features

* **records:** add a separate compound-owner V2 deletion worker, internal V2 issuer (`Preview`/`Execute` with reservation-bound preview commitments, three transactional inventories, birth continuity/certification and serving-lease fencing), direct-role claim/renew/finish commands and V2 activity/search/evidence routing through the nine-adapter registry. Adopt command-final live authorization with exclusive transaction protection, allowing a successful command to commit after expiry while rejecting new expired commands and forcing external TOAST payload materialization before final authorization; retain V1 deferred checks independently. Preserve exact guarded physical dispatch across a late claim/bind commit without authorizing expired completion or redispatch, and verify ordinary, prepared-transaction restart and physical recovery paths while keeping the historical deferred-check counterexample and permanent-deletion HTTP disabled.
* **records:** route V1 S3 attachment purge and its claim/complete/retry/resolve stages through worker-only verified authority commands, immutable operation associations and exact-version receipts; validate every referenced backend before preparation commits, preserve shared objects and settle quota once. Keep deletion HTTP disabled and full source/remote-capability acceptance pending.
* **migrate:** support explicit ordered function hardening replacements in C81 while preserving frozen predecessors. Run the deferred primary-subject validator under its constrained migrator owner, verify its exact triggers and table RLS, and retain content-read and execute restrictions.
* **records:** acquire generic serving deletion-fence row locks through a runtime-only command with epoch-first ordering and a fresh database clock, preserving existing lease ownership and revocation semantics.
* **deploy:** extend the isolated source candidate to guard ABI v4 and specify real ID reuse, typed baseline/fault evidence and extra-FD retirement ordering. Source/C81 admission, real VM and semantic-negative evidence, and full G2 acceptance remain pending; permanent-deletion HTTP stays disabled.
* **deploy:** bind the restricted audit reader to the original observer through PID1's authenticated pidfd and actual held executable, preserving real process/confinement checks and existing capability masks. Reuse the same opened object for broker handoff and hash it without shared-offset dependence; real source calibration and full G2 acceptance remain pending.
* **deploy:** retain bounded runtime broker/reader failure phases until the existing terminal error output after cleanup, preserving the ACK console close and inherited-stderr ownership. Distinguish pinned-process rejection sites through the existing redacted traceback; keep all authority checks and source acceptance gates unchanged.
* **deploy:** allow the fixed authenticated DELETE to continue without a new actor or permit when its existing target and group have matching observed offline/release sequences, with release absent or strictly later than offline. Preserve earlier identity and phase gates, the all-zero live authorization path, executable verification, native LSM restrictions and full settlement/retirement obligations. Contradictory sequences still fail; offline continuation is not a retired ACK or evidence of the previous HTTP failure's cause. Complete source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.
* **records:** add source-authority provisioning and offline enrollment, retirement barrier and exact W2 terminal/pin verification, with conditional Compose maintenance and credential checks. Enrollment requires externally fenced old writers; permanent-deletion HTTP remains disabled and complete source recovery is not yet available.
* **attachments:** persist local namespace/incarnation and per-attempt write obligations, serialize physical I/O with descriptor-relative cross-process key guards, and recover registered temporary files and exact cleanup receipts after process death. Route upload, preview and portability writes through the managed writer; share fenced cleanup across publication, GC and local purge, with durable artifact provenance and once-only quota settlement.
* **records:** add one-shot local namespace provisioning under the Blob owner's OS identity and a direct platform-admin database identity. Runtime startup requires an admitted tree; source-enabled adoption and full cold recovery remain blocked without the outer handoff, and permanent-deletion HTTP remains disabled.
* **records:** enforce project-wide source-authority blocking for unlocatable W1 source history without blocking unrelated canonical sources or the separate record ledger; keep terminal replay subject to the same check. Register the source-retirement suite in both integration profiles and retain verbose local evidence.
* **records:** isolate cleanup consumer identities per document and user so opener-copied tabs cannot reuse another tab's cleanup receipts or cursor. Preserve same-document restarts and reconcile newly opened or reloaded documents before streaming.
* **records:** add server-issued `rec2_` allocations and durable ordinary/evidence/comparison publication recovery, retaining the original request after an uncertain response, reload or consumed draft. Reconcile prospective cleanup targets through allocation ownership with an explicit pending result; keep current read authorization separate. Birth activation, rollback continuity and V2 issuer acceptance remain incomplete; permanent-deletion HTTP stays disabled.

* **migrate:** bind the mandatory deletion-worker role into the C81 privilege manifest, provision its independent Compose secret, and verify direct worker identity and exact catalog privileges in a read-only snapshot. Preserve historical two-role manifests; schema admission does not enable permanent-deletion HTTP or start a worker.
* **records:** add internal trash/restore application operations with original-CAS idempotency, lifecycle-only persistence and search/activity projection; replay old successes without undoing later transitions. Display trash state on existing read/search surfaces without enabling a trash page or permanent-deletion HTTP.
* **records:** distinguish unavailable backup inventory from a known-empty enumeration in the internal V2 issuer contract, encode explicit null disclosure with online-only completion, and bind availability/retention changes without relaxing legacy deletion or enabling gate issuance.
* **records:** add internal V2 Markdown/comparison adapters, gate-bound cleanup events and worker-only metadata purge/verify commands with exact reservation, fence and live-owner binding. Preserve other-owner comparison provenance and browser cleanup evidence. Actual issuer integration and successful worker purge remain unaccepted; permanent-deletion HTTP stays disabled.
* **records:** retain capability-authenticated external-delivery facts independently of online content, atomically finalize delivery and outbox state, and recover committed outcomes without duplicate sends or extended retry schedules. Add bounded V2 collaboration drain and durable handoffs; preserve late reports and stable purge receipts while keeping unprovable backup inventory unavailable. Full issuer, recovery and production acceptance remain incomplete; permanent-deletion HTTP stays disabled.
* **records:** bind birth-capable runtime startup to protected process-specific executable manifests and current APP activation, retain checkpoint continuity through an independent read-only W2 principal, and keep ordinary fallback separate from producer availability. Stage launch admission closed until durable publication; enforce the same admission on direct existing-record, standalone-draft/checkpoint, evidence, comparison, delivery, import and processor mutations with nonblocking lock rechecks. Full birth enable/disable/recovery ceremony and production acceptance remain incomplete, and permanent-deletion HTTP stays disabled.
* **records:** add isolated source-maintenance fault barriers at actual APP/W1/W2 commits, anchor fsync and handoff publication, retaining original pending responsibility after a committed outcome loses its observer. Add independent root maintenance checkpoints, fresh C81 observations, begin-only cancellation records, cumulative generation continuity and invocation-bound management connections. Freeze one raw CIDATA image per guest case and close systemd activation routes with bounded private failure evidence. Unwitnessed-ready abandonment still requires an authenticated protocol decision; guest acceptance, review finding closure and complete G2 remain pending, and permanent-deletion HTTP stays disabled.
* **deploy:** reserve callback cleanup time within the original C80/C81 maintenance deadline, propagate it through administrator revocation and preparation failure cleanup, and complete the unsupported-platform source-maintenance rejection methods. Guest lifecycle and complete G2 acceptance remain pending.
* **deploy:** add authenticated, durable ready-disposition decisions for replacement C81 coordinators, retain original ready evidence and prevent uncertain ready acknowledgement from advancing refencing. Decode systemctl string arrays consistently in guest and host validation. Real guest recovery cutpoints and full G2 acceptance remain pending; permanent-deletion HTTP stays disabled.
* **deploy:** add an exclusive netplan mask exception confined to the isolated acceptance guest, preserving the runtime unit bytes and checking held identities across the single reload. Require exact guest manager evidence and host verification; parser smoke alone does not establish guest closure or G2 readiness.
* **deploy:** stop owned acceptance guests through the existing held shutdown path when a validated terminal failure arrives, preserving the original failure and actual wait/exit evidence instead of waiting for the full guest deadline.
* **deploy:** add a bounded fanotify/ptrace observer for the isolated multipath stop window, binding PID-file deletion to the original daemon and updating retained `/run` parent identities only after exact proof. Export strict stop preflight and transition evidence; real daemon closure and full G2 acceptance remain pending, with permanent-deletion HTTP disabled.
* **deploy:** keep the isolated DNS probe at exactly two explicit binds by covering the pinned image's declared data-volume target with its existing scratch bind; correct the NAT verifier's POSTROUTING hook to match the pinned Docker implementation. Full guest network and G2 acceptance remain pending.
* **deploy:** add bounded NETLINK_ROUTE observation to isolated guest network checks, bind exact veth link-local routes to registered bridge identities, and preserve caller deadlines and precise listener rejection. Add a private namespace preparation observer requiring per-device IPv6 readiness and fixed final reads before the sole route cleanup. Permit only the fixed pre-ready bridge startup disable transition, preserving forwarding history and requiring actual forwarding recovery before final reads and handoff; complete guest closure and G2 acceptance remain pending.
* **deploy:** accept the fixed carrier-only initial DISABLED notification before a fixture veth has ever forwarded, while retaining irreversible readiness boundaries and actual forwarding checks. Preserve the selection46 raw notification regression; full guest closure and G2 acceptance remain pending.
* **deploy:** bind isolated route-mutation fixture rejection to actual writer request/ACK exchanges and the production observer's raw multicast message, with bounded fork evidence and explicit child reaping. Preserve strict production rejection and historical failures; real guest closure and full G2 acceptance remain pending.
* **deploy:** admit exact IPv6 `ff00::/8` routes only on authenticated bridge/veth interfaces within the existing bounded observation window, and add an isolated fixture retaining kernel multicast routes. Other route and event rejection rules remain; full guest closure and G2 acceptance are pending.
* **deploy:** explicitly configure and verify SIGTERM for the isolated DNS probe, with a fixed signal handler and unchanged strict process-exit and endpoint-cleanup checks.
* **deploy:** capture the isolated guest kernel audit configuration before systemd unmounts `/boot`, then validate the immutable bytes against the same boot and kernel at audit initialization while retaining fresh runtime checks.
* **deploy:** give the isolated realm genesis file a fixed 512KiB storage limit across Python and the live Go launcher, retain generic 16KiB limits, and verify the complete genesis digest in the first root journal event. Storage and transport boundary checks remain separate from real guest and full G2 acceptance; permanent-deletion HTTP stays disabled.
* **deploy:** settle isolated initdb containers through one authenticated Docker wait after held-pidfd exit, then verify the original container's stopped state within the original deadline. Preserve process identity checks and fail closed on uncertain exit; full source and G2 acceptance remain pending.
* **deploy:** bind the isolated BPF observer to the original kernel's IDR and audit split call sites, and add authenticated audit-reader and full timestamp/occurrence handling. Static binding and native compilation pass; transient published objects that fail FD creation expose an unresolved object-info contract, so broker integration, full host replay and real VM acceptance remain incomplete. Permanent-deletion HTTP stays disabled.

* **license:** adopt AGPL-3.0-only for Houfeng-owned code; retain third-party notices, expose source/license links, and publish signed corresponding-source and license assets before images.

* **ip-quality:** add revisioned, immutable report products with independent provider locations and scoped raw scores, ASN/RDAP intelligence, fixed DNSBL/DROP checks, bounded SMTP greeting probes, Center-only optional credentials, and a compact seven-module report with historical identity and visible-only enrichment refresh. Preserve legacy queue compatibility, runtime ACLs and known risk facts during partial collection.
* **ip-quality:** integrate a pinned, embedded IPQuality fork for four anonymous regional-access probes and keyless geography, preserving the other three service probes and provider provenance. Add immutable IP-type comparison evidence and optional paired GeoLite credentials without rewriting historical results.
* **ip-quality:** support negotiated IPv4, IPv6 and dual-stack manual collection with scope-conflict handling and recorded-only completion; compact the six default identity facts, service conclusions and semantically colored per-source risk displays.
* **web:** bring the accepted compact VPS dialog design into the real frontend: common facts plus one optional section, searchable grouped country input, retained hidden IPv6/SSH values, native usage-state/importance controls, and read-only service/domain dossiers with full URL copy/open actions. Preserve real facts saving, conflicts and existing create flows; service/domain editing APIs remain deferred.
* **web:** isolate facts and dossier styles under the VPS owner. Rebase measured source/built-CSS ceilings for the two local surfaces and entry-JS gzip from 110738 to 111670 bytes (+932); retain existing color, duplicate-selector, importance, font and async-JS ceilings.

* **web:** add shared-state VPS directory and table views with persistent presentation preference, URL-preserved search and selection, and an inline asset inspector. Existing VPS management and onboarding destinations remain shared.
* **web:** separate compact, collapsible VPS quick inspection from a shared independent detail workspace, organize full detail by responsibility, and retain inventory context on return navigation.
* **web:** expand table quick inspection beneath the selected row, support global dark/light themes in both VPS layouts, and remove redundant inventory explanatory copy.
* **web:** unify both VPS layouts with the shared shell and component visual language, replacing independent palettes and serif headings with common semantic tokens and layout-based view names.
* **web:** unify both VPS detail capability modes with compact identity headers, existing update/observation times, business/renewal and monitoring evidence first, quieter section navigation, and grouped management entries without changing management contracts.
* **web:** rebuild VPS detail as a compact infrastructure asset-and-facts workspace: flexible connection facts beside a bounded billing summary, independent observation/resource/activity sections, true subscription names with inline amount/cadence, restrained typography, adjacent copy/actions, and less repeated status/title text. Preserve shared light/dark surfaces, inventory return context, business tabs, state rules and default-off read-only preview boundaries.
* **web:** refine VPS detail with shared observation columns, subordinate source-error explanations, clearer content surfaces, common fact rendering and lightweight empty resources. Preserve existing result/read-outcome/freshness distinctions and separate activity data time from event time without changing APIs or business state rules.
* **web:** flatten VPS association modals into full-value, labelled rows; separate monitoring configuration from observed health, give resources two content layers with independent actions, and keep long subscription/SSH fields readable. Clarify scoped empty entries, single unlinked-monitoring attention and registered renewal facts versus pending cancellation plans without changing business-state aggregation.

### Bug Fixes

* **deploy:** extend the bounded owner-probe completed-SETTLE diagnostic with a same-incarnation follow-up at the first observed detach, ACK commit, principal termination or broker exit. The fixed 16-byte type 7/version 1 packet carries twelve closed follow-up fields; preflight v6 retains six top-level keys and an eight-key settlement value. The follow-up can arrive without the original sample, and duplicate or excess packets invalidate the observation. Read retained evidence with bounded transcript and attachment scans; a stored close result is not a retained close_ref, ADDFD does not prove requester closure, and an observed guard record is not accepted removal without tracker, lifecycle and cleanup agreement. Preserve the original exception, cleanup and deadlines while allowing up to 250 ms of optional collection within the original authority deadline. Missing or truncated evidence does not establish absence or root cause. Restricted seven-parent, 69-owner and 24-transport component coverage does not establish full native or G2 acceptance; the new candidate run remains pending and permanent-deletion HTTP remains closed.

* **deploy:** accept the pinned CGROUP_DEVICE producer's exact zero-count metadata forms, with record sizes 0/0 or 8/16 and a 108-byte minimum for the latter. Keep metadata FD/pointers/counts and other tail fields zero, preserve scalar sizes through capture and independent replay, and retain the original SOCKET_FILTER probe, bootstrap BTF, program identity, log retry and FD contracts. Component acceptance does not establish the previous HTTP500 cause or full source/G2 readiness; permanent-deletion HTTP stays disabled.

* **deploy:** classify fixed lexical markers only in the original owner-start HTTP500 response after the existing deadline and body-size checks, attaching the category to the same rejected exception. Carry a mandatory nullable `start_error` in the preflight diagnostic, reject older shapes in the independent collector and preserve exception, cleanup, history packets and deadlines. Labels expose no response text and do not prove execution provenance, root cause or DELETE/HTTP causality; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.

* **deploy:** project the latest retained owner-create load's trusted type/license classification and same-transaction recorded response ioctl outcomes through fixed V4 history packets and history JSON v2. Match the complete retained transcript with strict identity, duplicate, state and returned-FD checks; reject V3/JSONv1 across consumers while preserving V2 stage packets, original authorization, cleanup and deadlines. Native results, response ioctl outcomes and requester consumption remain distinct; the evidence does not establish owner HTTP500 causality or full source/G2 acceptance, and permanent-deletion HTTP stays disabled.

* **deploy:** report a bounded snapshot of the unique retained owner-create invocation only after the original authenticated DELETE authorization fails. Keep seven command counts and latest retained native-result classifications separate from response delivery, and carry the fixed 64-byte snapshot as a fourth private diagnostic category with strict nine-field owner values. Preserve authorization, target state, cleanup, deadlines and the original eight-byte stage packets; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.

* **deploy:** reserve the first qualifying owner-create BPF handler rejection before the existing single denial attempt, then make a best-effort fixed broker-stage 45–51 report after that denial returns and before held-notification cleanup. Preserve denial order, return values, cleanup precedence and handler error links; keep one broker slot and zero mount detail. The stage does not prove delivered denial, kernel results, first fault or owner HTTP500 causality; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.

* **deploy:** retain the first actual effect-registry target predicate refusal in the existing DELETE diagnostic value and append its closed G label to the original 54-byte terminal stage. Preserve the single policy, predicate order, one lookup, errors and all four consumers; reset working values independently of captured evidence. Require the candidate-bound decoder's new format. The label does not establish historical cause or correlate DELETE with owner HTTP500; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.

* **deploy:** retain the first actual DELETE authorization refusal in the existing BIND diagnostic value and append its closed A label to the original terminal stage. Preserve predicate and helper call order, original error folding, early success, task/FD ownership and caller fault handling; require the candidate-bound decoder's new 50-byte format. The label does not identify opaque helper causes or correlate DELETE with owner HTTP500. Component evidence does not establish real source or full G2 acceptance; permanent-deletion HTTP stays disabled.

* **deploy:** retain the actual BIND handler rejection boundary and checkpoint state at entry and after existing cleanup in the original broker failure slot. Preserve short-circuit order, original errors and FD ownership; extend the fixed control stage with bounded B/S/E fields and require the new format in the candidate-bound decoder. These observations do not identify the first fault or correlate it with owner HTTP500; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.

* **deploy:** retain closed control-operation, command, actual first/returned error boundaries, held-task cleanup and terminal-route classifications in the existing broker failure record. Preserve business decisions, original errors and defer/FD ordering, copy metadata into the original first-failure slot and emit one bounded fixed stage. The observation does not correlate control refusal with owner HTTP500 or establish source/G2 acceptance; permanent-deletion HTTP stays disabled.

* **deploy:** use Docker API 1.44 only for owner-probe container creation to remove the older API's nonrecursive read-only default. Preserve other request versions, the exact bind configuration, deadlines and complete inspection/OCI checks without negotiation or fallback. Component evidence does not establish live RRO support or full source/G2 acceptance; permanent-deletion HTTP stays disabled.

* **deploy:** defer reader-health observations interrupted at any of the four PIDFD poll positions without publishing reader state or advancing the ordinary broker loop. Return only actual poll errors through the observed selector API; retain generic boolean refusal, terminal fdinfo failures and event/owner-death/committed-effect fault handling. Verify pending socket evidence and deadlines with owned-child syscall injection; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.
* **deploy:** observe the selected runtime's cached features through one authenticated, bounded Docker Info request after an eligible owner-probe failure finishes cleanup. Carry only fixed classifications in the version-2 failure terminal diagnostic, retaining the original exception and operation deadline. Query-time publication does not establish the historical kernel probe, create-time inputs, or permission to change RO/RRO policy; full source/G2 acceptance remains pending and permanent-deletion HTTP stays disabled.
* **deploy:** carry bounded preflight exception evidence and copied owner-probe values in the existing failure terminal result, removing the separate console emitter. Preserve the original exception, cleanup and success-verifier refusal; require full installation/identity/integrity parsing before independent diagnostic interpretation. Traceback labels and component transport evidence do not establish root cause or source/G2 acceptance; permanent-deletion HTTP stays disabled.
* **deploy:** defer an incomplete reader-socket health observation on EINTR and skip the ordinary broker loop before any business progress. Retain terminal refusal in the event, owner-death and committed-effect callers, preserve PIDFD policy and all deadlines, and verify re-entry with owned-child clock/errno injection. The fixture does not establish natural signal causality, native guard success or source/G2 acceptance; permanent-deletion HTTP stays disabled.
* **deploy:** attach a bounded mount/options witness to the original OCI mount-options rejection, preserving the complete comparison and guard result. Carry the whole diagnostic through cleanup and switch all current consumers to fixed eight-byte V2 packets and eight-field owner values, with strict enum, credential, FD and errno checks. The witness exposes finite signatures rather than raw options and does not authorize a permission change or establish source/G2 acceptance; permanent-deletion HTTP stays disabled.
* **deploy:** classify the first bounded structural OCI difference only after the complete runtime specification comparison rejects. Preserve the original guard error and unpublished snapshot, use deterministic key/index traversal and fixed broker categories with work/byte/depth limits, and retain the existing credential datagram, errno and cleanup boundaries. Categories expose no field values and do not establish a root cause or source/G2 acceptance; permanent-deletion HTTP stays disabled.
* **deploy:** route the isolated Docker-managed containerd child through a distinct held launcher inode that sets umask 0022 before same-PID execution of the pinned target. Preserve the watched dockerd root, export WATCH before daemon registration, and independently replay the held pair and own-exec history with failed epochs closed. Keep generic permission and full OCI checks; synthetic exec evidence does not establish historical metadata or full source/G2 acceptance, and permanent-deletion HTTP stays disabled.
* **deploy:** expose the first evaluated bundle-prepare rejection predicate or stat-difference field through the existing bounded owner-probe wrapper diagnostic. Preserve permissions, original errors, short-circuit and I/O order, caller FD ownership and shared offsets, with one terminal packet and the existing public shape. Component evidence does not establish the original guest metadata, its cause or actor, or source/G2 acceptance; permanent-deletion HTTP stays disabled.
* **deploy:** replace the isolated source VM's fixed 64GiB disk admission with a versioned payload-derived staging budget, a 12GiB sampled growth window and 1GiB reserve. Preserve reboot accounting, stop retained families on capacity or typed storage-tool failure, publish bounded receipts atomically and verify the v2 contract independently. Polling is not a quota; real calibration and full G2 acceptance remain required, with permanent-deletion HTTP disabled.
* **deploy:** give new isolated source candidates a fixed `operational.v2` 4GiB growth window and clone eligible immutable inputs with FICLONE, preserving content and inode checks, strict unsupported-error fallback, sampled accounting and the 1GiB reserve. Historical receipts stay unchanged; complete successful peak calibration and full G2 acceptance remain required, with permanent-deletion HTTP disabled.
* **deploy:** add explicit fixed-batch source artifact retirement with historical receipt/content and inode binding, retained metadata, durable manifest/intent/completion records, interruption recovery and fail-closed reader checks. Require the shared run lock and complete reference/activity inspection; retirement removes original-disk replay capability and charged allocation is not physical release. Keep incomplete inspections retained and permanent-deletion HTTP disabled.
* **deploy:** distinguish isolated reader-health rejection branches and query endpoint event combinations through the existing bounded, deferred failure record. Preserve all checks, syscalls, error returns, first-failure priority and terminal publication; keep raw identities and payloads out of diagnostics. The probe does not establish a source logic repair or full G2 acceptance.
* **deploy:** retain the first actual runtime-container admission rejection through the existing private worker diagnostic, with fixed stages for container facts, sysinfo and identity checks. Preserve short-circuit order, syscalls, returned errors, accepted optional absence and deferred bounded publication; expose no raw paths, identities or payloads. This diagnostic does not establish a source logic repair or G2 acceptance.
* **deploy:** distinguish the first rejected mount's fixed Docker path category and exact volume `01777` class through bounded deferred diagnostics. Reuse the held stat, preserve writable-mode rejection and all filesystem checks, and expose no raw path or arbitrary mode. Path shape does not prove Docker provenance; real source and full G2 acceptance remain pending.
* **deploy:** separate created-container configuration promises from first-create runtime facts for the pinned Docker lifecycle. Derive canonical system-file paths independently, materialize and recheck rootfs user files before publishing the first BIND snapshot, and reject prospective facts in authority consumers. Preserve held bundle custody, exact replay and post-ACK failure cleanup; component checks do not replace real source or full G2 acceptance, and permanent-deletion HTTP stays disabled.
* **deploy:** raise the isolated source candidate's fixed cumulative audit evidence and result transport capacities while preserving complete wire history, hash formats, frame limits, deadlines and the existing host resource budget. Keep reboot bodies in their authenticated protocol/parsed files instead of duplicating them in the bounded receipt. Real calibration, independent implementation review and full G2 acceptance remain required; permanent-deletion HTTP stays disabled.

* **deploy:** reconcile the source PID1 observer-binding validator with generated allocator windows and IDR cursor/spinlock layout, preserving strict pinned metadata and running-kernel checks. Retain a bounded, private first-failure stage for early bootstrap diagnosis; real source calibration and full G2 acceptance remain pending.

* **deploy:** stage the isolated source launcher in exclusive root-owned `/opt/g2-launch`, reject noexec mounts and interpreter-bearing seed ELF, and generate trusted root-owned seed inodes without changing host staging ownership. Gate runtime admission on the original broker's once-only verified PID1 root handoff, replay its native start and bootstrap ordering, and validate observer rights by authenticated message kind. Real guest acceptance and complete G2 remain pending; permanent-deletion HTTP stays disabled.
* **deploy:** parse the isolated BPF bootstrap policy without feature-probe syscalls, match the pinned Go thread-clone ABI, enforce explicit native revocation phases, and preserve pre-seal status and separate aggregate/frame limits. Retain actual raw-audit and terminal-exit evidence and select source attempts by the latest exact-scenario manifest. Missing real probe/fault coverage and full guest/G2 acceptance remain unresolved; permanent-deletion HTTP stays disabled.
* **tests:** replay historical record-deletion backups through independent ledger/witness databases, the production verifier and a held maintenance fence; seed V1 preview/fence history before C81 with the activated deployment identity. Preserve delayed-outcome checks against newer leases. Deferred purge-trigger permissions and full recovery acceptance remain unresolved; permanent-deletion HTTP stays disabled.
* **records:** acquire ranked record mutations' legacy reservation and deletion-fence row locks through the existing restricted command, preserving direct runtime DML revocation, lock order and exact object scope; serving-lease fence locking remains unaccepted.
* **tests:** provision protected executable-bound processor launch files and matching APP registrations in owned containers before exercising crash and recovery cutpoints; retain production launch validation and isolate helper configuration from the host environment.
* **tests:** reject ownerless portability purge without changing inventory or receipts, and preserve successful target-export removal, unrelated export bytes, origin tombstones and immutable replay through real managed local artifacts and worker claims. Preserve race instrumentation in the isolated processor helper with a static CGO build when requested.
* **records:** acquire revision, lifecycle, collaboration, draft, evidence and processor resources in ranked transactions, recheck current actors and routes after waits, and evaluate idempotency/outbox leases against fresh database time. Retain expired pending and processing outbox responsibility; only terminal events are eligible for retention cleanup. Complete database writer cutover and birth authority remain unaccepted, and permanent-deletion HTTP stays disabled.
* **records:** revalidate import actor, source, plan, allocation and durable target routes in the same admitted transaction as managed dispatch; retain exact replay and late outcome facts. Order import job locks before Blob fences and reject changed routes rather than extending a transaction with earlier-rank locks.
* **evidence:** route native and imported payload persistence through restricted canonical-hash and owner checks, remove raw runtime payload insertion, and verify decompressed canonical bytes before accepting evidence. Keep signature verification in trusted Go and remove unsupported ordinary-runtime recovery writes.
* **web:** keep pending publication titles and attributes visible without permitting edits, distinguish unconfirmed references from invalid ones, and restore reservation retry/discard feedback after reload. Keep capture feedback inside its dialog, clear resolved errors, preserve keyboard focus and serialize reservation recovery with publication. Clear matching comparison save errors after successful replay without clearing evaluation errors.
* **records:** bind pending ordinary, evidence and comparison publication targets to live cleanup handling, close affected content and retry actions across tabs, and prevent late restoration after cleanup. Remove comparison retry metadata for a cleaned destination even when its sources remain readable.
* **records:** mediate comparison inventory mutations and guard their database inputs under the shared decision fence; admit the exact trigger catalog and constrained export job commands. V1 caller-owner binding and real V2 issuance remain unaccepted.
* **records:** resume exact birth confirmation when replaying applied imports after current authorization, including lost APP acknowledgements and failed or lost confirmation. Preserve pending certification without allocating new identities or repeating archive I/O.
* **records:** preserve conflicting batch idempotency errors and reject stale external-delivery owners during overlapping takeover without disguising known lease loss as a route retry.
* **records:** return the same import plan conflict after restart and during dry-run replay as cached apply, preserving early rejection of altered allocation bindings and separate invalid-archive errors for corrupt bytes.
* **records:** preserve stale evidence-preview conflicts during ranked discovery and recheck claimed external deliveries without creating missing epochs. Permit exact live-owner cancellation after a deletion gate while retaining authority errors and the unresolved terminal-drain boundary.

* **attachments:** reject raw attachment publication updates and V2 cleanup authority or receipt mutations; explicitly select read-committed isolation for publication binding and local portability purge. Initialize and durably register anonymous temporary inodes before exposing their names so interruption cannot strand unidentified files.

* **records:** reject retired source-authority passwords across renamed principals and purposes using immutable, role-independent secret fingerprints alongside exact credential commitments; retain atomic staging and exact replay without claiming complete recovery handoff.

* **web:** correct probe-deletion confirmation to disclose removal of raw observations and daily aggregates while preserving the target and existing events; align component examples, the 33-case core route matrix, and deployment-input documentation with current behavior.
* **records:** represent unenumerable offline browser copies explicitly as `count_status=unknown` with a null count, bind preview commitments to the new count protocol, and reject unknown counts from other owners without changing managed-backup counts.
* **records:** make browser draft cleanup durable and atomic with permanent tombstones, captured user generations and exact bigint cursors; reject late writes after cleanup/logout, sweep expired buffers before restoration, and preserve drafts on 401. Surface failed logout cleanup for explicit retry rather than falling back to memory.
* **evidence:** carry authorized comparison source-record ownership separately from revision context, bind it in signed save intents, and reject unresolved or changed ownership without changing historical canonical result payloads.
* **evidence:** index native comparison sources and metadata-only revisions atomically with their result; preserve certified source identities when copying a result, reject tampered ownership, and leave unproven imported provenance incomplete without rewriting canonical payloads.
* **evidence:** verify the actual comparison dependency index and count distinct retained other-owner results in one read-only deletion-preview snapshot. Reject incomplete provenance and stale targets, preserve retained payloads and lineage, and keep index health separate from deletion-adapter readiness.
* **evidence:** read comparison deletion health, canonical dependency coverage and preview inventory in one streaming PostgreSQL statement, preserving existing digest bytes and rejecting missing payloads/completions. Keep public read-only snapshot semantics; issuer commit safety still requires the shared writer protocol.
* **records:** use closed revision resource declarations for actual sorted acquisition, including draft cleanup, comparison provenance, persisted memberships, physical idempotency key scopes and stale projection state. Preserve deterministic identities and original import GC observations; acquisition does not replace authorization or prove complete SQL writer cutover.
* **records:** add authenticated cleanup synchronization with exact event acknowledgements after durable browser cleanup, bounded authorization reconciliation, and source-scoped invalidation of comparison retry metadata and loaded evidence views. Keep connection failures retryable without revoking otherwise valid session capabilities.
* **records:** count in-flight external notification deliveries as possible surviving copies in deletion previews and backup audits, preserving delivery-level counts across retries instead of treating a missing final attempt as zero.
* **test:** bind the isolated MinIO console to loopback as well as the S3 API, avoiding the provider's default all-interface console listener.
* **attachments:** let durable GC and attachment purge delete an authorized exact S3 version after it becomes noncurrent, preserving newer versions and delete markers. Keep ordinary reads/deletes current-only, verify exact content and absence, and settle takeover/replay receipts and physical quota once.
* **attachments:** fence imported attachment registration with pre-Put per-key durable GC history observations and explicit read-committed locking. Reject late imports even after GC completion, preserve shared references, and atomically account imported logical/physical bytes without charging applied replays.
* **attachments:** prevent ordinary publication cleanup from deleting retained deduplicated objects, fence new blob/part references while cleanup is claimed or awaiting retry, and use fresh read-committed eligibility checks. Keep noncurrent publication versions pending under the ordinary current-only delete contract.
* **migrate:** avoid redundant privilege serialization/parsing and tuple comparison copies during ACL contract compilation; validate parsed tuple order in one pass and format decoder diagnostics only on failure, retaining canonical validation and exhaustive predecessor-chain coverage.
* **ip-quality:** show IP types as short labels without conceptual explanations, and shorten service-evidence copy while preserving diagnostic details.
* **ip-quality:** remove unimplemented provider placeholders and invented score bands; preserve country provenance, IPv4/IPv6 isolation and unknown results rather than inferring clean risk or service availability.
* **agent:** preflight Bash >=4 and jq before installation or upgrade changes, fail detector modules safely when dependencies disappear, and include corresponding detector source, assets, license and build materials in the existing signed-checksum release assets.
* **ip-quality:** retain Spamhaus DROP entries with unknown RIR metadata and compare explicit country codes rather than mixing codes with display names, preventing valid datasets from being rejected and false location disagreements.
* **ip-quality:** restore seven bounded anonymous service probes with service-specific business evidence, direct address-family clients and safe failure diagnostics; preserve historical probe revisions and custom adapter behavior.
* **ip-quality:** distinguish JavaScript regex literals from division when extracting service-page JSON, including unary/logical expression boundaries; ignore quoted, commented and regex-contained lookalikes without losing subsequent real service facts.
* **ip-quality:** bind all database results to one deterministic report IP, restore provider-specific fields and strict ProxyCheck v3 parsing, preserve unknown/false/zero distinctions, and keep database risk independent of service availability without averaging vendor scores.
* **web:** replace the composite IP quality score with incomplete-evidence-aware database risk assessment; distinguish partial/stale reports, enabled-source success rates, anonymous service scope and historical probe trust.
* **web:** reset stale inventory scroll on detail entry, close the management menu reliably from its trigger, and preserve the mobile overflow menu's accessible name.
* **web:** remove unreachable legacy styles, improve inventory and account-label contrast, and move column-width defaults ref updates out of render.
* **web:** improve shared tab and light-theme secondary-text contrast instead of maintaining VPS-only color overrides.
* **web:** keep the VPS detail management menu inside narrow viewports, restore fallback keyboard dismissal and post-dialog focus, and remove obsolete fact-grid spans that created implicit columns.
* **web:** avoid healthy overall runtime claims from incomplete observations, deduplicate equivalent freshness timestamps, and make copy success/failure feedback and resource-row hover contrast consistent.
* **web:** preserve inventory context through VPS business tabs and filter changes, distinguish system-summary freshness from asset observations, retain valid monitoring findings during IP-source failures, and improve narrow-screen action targets and shared control accessibility.
* **web:** stabilize service Modal information groups and full-width entry copying, align stale observation source times and adjacent refresh actions, clarify actual report destinations and pending-cancellation billing dates, and prevent short dialogs from scrolling the main workspace underneath.
* **web:** restore the monitoring detail mount guard during StrictMode effect replay so successful linked-VPS reads appear and the real VPS return link becomes available, while retaining route and request ownership guards.

## [1.49.0](https://github.com/xiangnan0811/houfeng/compare/v1.48.1...v1.49.0) (2027-01-01)


### Features

* **monitoring:** 增加主机 I/O 观测和同步诊断，改进心跳告警与恢复评估 ([#760](https://github.com/xiangnan0811/houfeng/issues/760)) ([3191c4a](https://github.com/xiangnan0811/houfeng/commit/3191c4ab84f80e2a76a312f4e38047d162bcc26d))

## [1.48.1](https://github.com/xiangnan0811/houfeng/compare/v1.48.0...v1.48.1) (2026-12-31)


### Performance

* **monitoring:** 精简列表和历史详情读取，联动显示八组趋势读数 ([#758](https://github.com/xiangnan0811/houfeng/issues/758)) ([ac0dc25](https://github.com/xiangnan0811/houfeng/commit/ac0dc25022886af2a9846b30990fed1d347a2fbb))

## [1.48.0](https://github.com/xiangnan0811/houfeng/compare/v1.47.0...v1.48.0) (2026-12-31)


### Features

* **monitoring:** 完善八行趋势图和七日基线，支持全局告警触发条件 ([#756](https://github.com/xiangnan0811/houfeng/issues/756)) ([b85fc7a](https://github.com/xiangnan0811/houfeng/commit/b85fc7a4316eeaed770d354d58d570e2a42271fa))

## [1.47.0](https://github.com/xiangnan0811/houfeng/compare/v1.46.3...v1.47.0) (2026-12-31)


### Features

* **deploy:** Center 升级自动选择正式备份或协调冷备并在观察通过后清理 ([#754](https://github.com/xiangnan0811/houfeng/issues/754)) ([8829d2b](https://github.com/xiangnan0811/houfeng/commit/8829d2bca802b106b62360fb002788027c9ba868))

## [1.46.3](https://github.com/xiangnan0811/houfeng/compare/v1.46.2...v1.46.3) (2026-12-30)


### Bug Fixes

* **deploy:** 续跑升级成功后自动清理已核验的临时冷备 ([#752](https://github.com/xiangnan0811/houfeng/issues/752)) ([a9f31f0](https://github.com/xiangnan0811/houfeng/commit/a9f31f071d6d44aa520e64272923f4a06410648c))

## [1.46.2](https://github.com/xiangnan0811/houfeng/compare/v1.46.1...v1.46.2) (2026-12-30)


### Performance

* **center:** reduce sync and background database load ([#750](https://github.com/xiangnan0811/houfeng/issues/750)) ([cdfe7d8](https://github.com/xiangnan0811/houfeng/commit/cdfe7d827324c72785b6368fae652909b583b77e))

## [1.46.1](https://github.com/xiangnan0811/houfeng/compare/v1.46.0...v1.46.1) (2026-12-28)


### Bug Fixes

* **agent:** honor Retry-After on protocol health checks ([#748](https://github.com/xiangnan0811/houfeng/issues/748)) ([0ed31ae](https://github.com/xiangnan0811/houfeng/commit/0ed31aec6b59f16789aaaaefcde67024aac1df08))

## [1.46.0](https://github.com/xiangnan0811/houfeng/compare/v1.45.1...v1.46.0) (2026-12-28)


### Features

* **center:** expose read-only runtime and capacity diagnostics in settings ([b9ed211](https://github.com/xiangnan0811/houfeng/commit/b9ed21164f23a4b8d9b6e86dbe593bf04b47ab55))
* **center:** 在设置中提供运行健康与容量诊断 ([c5d399a](https://github.com/xiangnan0811/houfeng/commit/c5d399ab3a914585742e9166f13687b6c3bc3ff1))

## [1.45.1](https://github.com/xiangnan0811/houfeng/compare/v1.45.0...v1.45.1) (2026-12-27)


### Bug Fixes

* **incidents:** 避免无变化的心跳巡检干扰并发告警评估 ([#741](https://github.com/xiangnan0811/houfeng/issues/741)) ([85d3a4e](https://github.com/xiangnan0811/houfeng/commit/85d3a4e5af1618c010e4cb46b5993136c978eb21))

## [1.45.0](https://github.com/xiangnan0811/houfeng/compare/v1.44.1...v1.45.0) (2026-12-27)


### Features

* **web:** 重构候风控制台与全站工作流 ([#739](https://github.com/xiangnan0811/houfeng/issues/739)) ([ff99f0f](https://github.com/xiangnan0811/houfeng/commit/ff99f0fc01960eea8f3b64caec893c1caaf3303d))

## [1.44.1](https://github.com/xiangnan0811/houfeng/compare/v1.44.0...v1.44.1) (2026-12-26)


### Performance

* **monitoring:** 减少告警评估和历史压缩的重复查询 ([#737](https://github.com/xiangnan0811/houfeng/issues/737)) ([145e2e4](https://github.com/xiangnan0811/houfeng/commit/145e2e46fa566c0a4235aa62a6c99265a22d801b))

## [1.44.0](https://github.com/xiangnan0811/houfeng/compare/v1.43.3...v1.44.0) (2026-12-24)


### Features

* **monitoring:** 支持 3 秒采样和分层历史，兼容跨版本证据恢复 ([#736](https://github.com/xiangnan0811/houfeng/issues/736)) ([2cb40c4](https://github.com/xiangnan0811/houfeng/commit/2cb40c4e2a68cc1636bd490cac1ae141d748a819))


### Bug Fixes

* **ci:** 保留发行标签校验后的完整提交历史 ([#734](https://github.com/xiangnan0811/houfeng/issues/734)) ([0327556](https://github.com/xiangnan0811/houfeng/commit/0327556eb03c09649d0b3ee937d227e81bb1b48c))

## [1.43.3](https://github.com/xiangnan0811/houfeng/compare/v1.43.2...v1.43.3) (2026-12-23)


### Bug Fixes

* **ci:** 发行前校验精确 main CI 并绑定制品来源 ([#730](https://github.com/xiangnan0811/houfeng/issues/730)) ([2da5a40](https://github.com/xiangnan0811/houfeng/commit/2da5a408ff6a178157ec29c884bdb59a57dc8d59))
* 缩短 Agent 同步响应等待并修复告警回执与采集恢复 ([#733](https://github.com/xiangnan0811/houfeng/issues/733)) ([bbc7fc7](https://github.com/xiangnan0811/houfeng/commit/bbc7fc7baa3a3fdc4cf8530b41800c114da4efc2))


### Performance

* **ci:** 停止正式镜像构建导出 GHA 缓存 ([#732](https://github.com/xiangnan0811/houfeng/issues/732)) ([0ddfb79](https://github.com/xiangnan0811/houfeng/commit/0ddfb79f97a833067221143e50ed73cd4325e8a0))

## [1.43.2](https://github.com/xiangnan0811/houfeng/compare/v1.43.1...v1.43.2) (2026-12-22)


### Bug Fixes

* stabilize managed Compose startup and upgrade ClamAV to 1.4.7 ([#724](https://github.com/xiangnan0811/houfeng/issues/724)) ([7455f0d](https://github.com/xiangnan0811/houfeng/commit/7455f0d4650ed4500ebe7f8f9e49dac656334a28))

## [1.43.1](https://github.com/xiangnan0811/houfeng/compare/v1.43.0...v1.43.1) (2026-12-22)


### Bug Fixes

* 避免中心恢复后误报失联并保证订阅提醒审计一致 ([#723](https://github.com/xiangnan0811/houfeng/issues/723)) ([fe15bb7](https://github.com/xiangnan0811/houfeng/commit/fe15bb74c185b527578bf3ea06962e33025cce04))


### Documentation

* 明确长任务进度提醒、范围取舍和清理责任 ([#721](https://github.com/xiangnan0811/houfeng/issues/721)) ([de6efd3](https://github.com/xiangnan0811/houfeng/commit/de6efd35e999c6104f85e4f87fc624ba75b1aad3))

## [1.43.0](https://github.com/xiangnan0811/houfeng/compare/v1.42.0...v1.43.0) (2026-12-21)


### Features

* **agent:** 支持通过 Center 缓存或指定代理安装和升级 Agent ([#720](https://github.com/xiangnan0811/houfeng/issues/720)) ([9b8f428](https://github.com/xiangnan0811/houfeng/commit/9b8f42866a38f6445ba19f8bc373ec95ed9180fe))


### Documentation

* 明确本地删除与恢复的验收范围，移除已结案路线图 ([#717](https://github.com/xiangnan0811/houfeng/issues/717)) ([a8ec70a](https://github.com/xiangnan0811/houfeng/commit/a8ec70add4b9611d285a30c17172a90d56829d94))

## [1.42.0](https://github.com/xiangnan0811/houfeng/compare/v1.41.1...v1.42.0) (2026-12-20)


### Features

* 支持 Center 自动备份、异地恢复与 Agent 断线续报 ([#715](https://github.com/xiangnan0811/houfeng/issues/715)) ([277901b](https://github.com/xiangnan0811/houfeng/commit/277901b4f8c0ed84b79657092dc68b77feca018c))

## [1.41.1](https://github.com/xiangnan0811/houfeng/compare/v1.41.0...v1.41.1) (2026-12-19)


### Bug Fixes

* **records:** 恢复 PDF 永久删除并修复本地恢复连续性 ([#713](https://github.com/xiangnan0811/houfeng/issues/713)) ([2b397f1](https://github.com/xiangnan0811/houfeng/commit/2b397f16e3b3e1ee2d2a1dc62adab8b5eca18f27))

## [1.41.0](https://github.com/xiangnan0811/houfeng/compare/v1.40.1...v1.41.0) (2026-12-17)


### Features

* **records:** 开放普通本地部署的永久删除与回收站自动清理 ([#712](https://github.com/xiangnan0811/houfeng/issues/712)) ([fee852d](https://github.com/xiangnan0811/houfeng/commit/fee852db0eb3c8133b92c700c28a61f47c1933eb))
* **records:** 校验普通恢复一致性并按部署身份保护删除签发 ([#710](https://github.com/xiangnan0811/houfeng/issues/710)) ([dc03f60](https://github.com/xiangnan0811/houfeng/commit/dc03f60bd54e08f64ab7a18b39ccb5b93bc2f0a3))

## [1.40.1](https://github.com/xiangnan0811/houfeng/compare/v1.40.0...v1.40.1) (2026-12-16)


### Bug Fixes

* **records:** 按合同版本读取删除状态并统一附件恢复库存排序 ([#707](https://github.com/xiangnan0811/houfeng/issues/707)) ([7fb4226](https://github.com/xiangnan0811/houfeng/commit/7fb422692300e78387ba7309df33808d6829d572))

## [1.40.0](https://github.com/xiangnan0811/houfeng/compare/v1.39.0...v1.40.0) (2026-12-15)


### Features

* **recovery:** 支持受保护的本地 Compose 源备份、迁移与复服 ([#699](https://github.com/xiangnan0811/houfeng/issues/699)) ([153bf0e](https://github.com/xiangnan0811/houfeng/commit/153bf0e1d487eb4ca93b35e9774d1b3fd56a3480))

## [1.39.0](https://github.com/xiangnan0811/houfeng/compare/v1.38.0...v1.39.0) (2026-12-14)


### Features

* **records:** 支持回收站保留策略、容量统计与受保护记录管理 ([#697](https://github.com/xiangnan0811/houfeng/issues/697)) ([24efca4](https://github.com/xiangnan0811/houfeng/commit/24efca454916bf8939cd9905cf60c4edc1214449))

## [1.38.0](https://github.com/xiangnan0811/houfeng/compare/v1.37.3...v1.38.0) (2026-12-14)


### Features

* **records:** manage attachment uploads and exact-version cleanup on C87 ([#695](https://github.com/xiangnan0811/houfeng/issues/695)) ([5873902](https://github.com/xiangnan0811/houfeng/commit/5873902ce9c06b9ca912efcf8f53aad06fa514e3))

## [1.37.3](https://github.com/xiangnan0811/houfeng/compare/v1.37.2...v1.37.3) (2026-12-12)


### Bug Fixes

* **records:** recover ordinary Compose evidence ([#690](https://github.com/xiangnan0811/houfeng/issues/690)) ([ec59362](https://github.com/xiangnan0811/houfeng/commit/ec59362d4796354585b11d309f35aeae08e6005b))

## [1.37.2](https://github.com/xiangnan0811/houfeng/compare/v1.37.1...v1.37.2) (2026-12-11)


### Bug Fixes

* **records:** bridge witnessed source replay cursors ([#688](https://github.com/xiangnan0811/houfeng/issues/688)) ([3ce6937](https://github.com/xiangnan0811/houfeng/commit/3ce69370228c29a10398b57a3408877a7f6ad341))

## [1.37.1](https://github.com/xiangnan0811/houfeng/compare/v1.37.0...v1.37.1) (2026-12-11)


### Bug Fixes

* **records:** replay draft publication after lost acknowledgement ([#686](https://github.com/xiangnan0811/houfeng/issues/686)) ([c980c27](https://github.com/xiangnan0811/houfeng/commit/c980c27a6c26542b7d2b2a895a076d59cea7157e))

## [1.37.0](https://github.com/xiangnan0811/houfeng/compare/v1.36.0...v1.37.0) (2026-12-10)


### Features

* **records:** add the ordinary Compose deletion worker ([#684](https://github.com/xiangnan0811/houfeng/issues/684)) ([ca29146](https://github.com/xiangnan0811/houfeng/commit/ca2914620ff2e611f7b72bb5a2bccf0e88154472))

## [1.36.0](https://github.com/xiangnan0811/houfeng/compare/v1.35.0...v1.36.0) (2026-12-10)


### Features

* **records:** register search recovery readiness ([#681](https://github.com/xiangnan0811/houfeng/issues/681)) ([a9c713f](https://github.com/xiangnan0811/houfeng/commit/a9c713f31601d9848ebf26beb0b1615c96623a71))


### Bug Fixes

* **records:** require reevaluation after Comparison save refusal ([#683](https://github.com/xiangnan0811/houfeng/issues/683)) ([655f8b3](https://github.com/xiangnan0811/houfeng/commit/655f8b36d923d07cbea01ecf7159dfcd02c32b25))

## [1.35.0](https://github.com/xiangnan0811/houfeng/compare/v1.34.0...v1.35.0) (2026-12-08)


### Features

* **records:** support forward ordinary Compose restore ([#679](https://github.com/xiangnan0811/houfeng/issues/679)) ([4002035](https://github.com/xiangnan0811/houfeng/commit/400203568eb32e5673b99fc25639cc3daee6547a))

## [1.34.0](https://github.com/xiangnan0811/houfeng/compare/v1.33.3...v1.34.0) (2026-12-08)


### Features

* **records:** restore fenced Compose source launches ([#677](https://github.com/xiangnan0811/houfeng/issues/677)) ([4254f1f](https://github.com/xiangnan0811/houfeng/commit/4254f1fda803a76867877e59e315c3dbc9f57c4f))

## [1.33.3](https://github.com/xiangnan0811/houfeng/compare/v1.33.2...v1.33.3) (2026-12-07)


### CI

* **deploy:** sign Compose assets and align cold upgrade checks ([#675](https://github.com/xiangnan0811/houfeng/issues/675)) ([e6b7c58](https://github.com/xiangnan0811/houfeng/commit/e6b7c5847f3a86a7b2e8be11cf9c8665f74ad03c))

## [1.33.2](https://github.com/xiangnan0811/houfeng/compare/v1.33.1...v1.33.2) (2026-12-06)


### Bug Fixes

* report ordinary cold upgrade completion ([#673](https://github.com/xiangnan0811/houfeng/issues/673)) ([a92974b](https://github.com/xiangnan0811/houfeng/commit/a92974bbc79bc9ecca2b0082165da52d0701b5b2))

## [1.33.1](https://github.com/xiangnan0811/houfeng/compare/v1.33.0...v1.33.1) (2026-12-06)


### Bug Fixes

* **records:** show checklist promotion feedback ([#671](https://github.com/xiangnan0811/houfeng/issues/671)) ([b4852e2](https://github.com/xiangnan0811/houfeng/commit/b4852e237c7597aee28ce7ead92c38f4c803d4ed))

## [1.33.0](https://github.com/xiangnan0811/houfeng/compare/v1.32.1...v1.33.0) (2026-12-06)


### Features

* **records:** add manual trash and restore ([#669](https://github.com/xiangnan0811/houfeng/issues/669)) ([bb93b47](https://github.com/xiangnan0811/houfeng/commit/bb93b470976b6053cbb321d5250a3b13d44b14e5))

## [1.32.1](https://github.com/xiangnan0811/houfeng/compare/v1.32.0...v1.32.1) (2026-12-05)


### Bug Fixes

* support managed Compose backups with partial Agent state ([#667](https://github.com/xiangnan0811/houfeng/issues/667)) ([2491946](https://github.com/xiangnan0811/houfeng/commit/2491946989b27938d93266c0240257d2804560cf))

## [1.32.0](https://github.com/xiangnan0811/houfeng/compare/v1.31.0...v1.32.0) (2026-12-05)


### Features

* add coordinated Compose backup and restore ([#665](https://github.com/xiangnan0811/houfeng/issues/665)) ([1b9705d](https://github.com/xiangnan0811/houfeng/commit/1b9705dd110d7dfcf8a7a5ddf10b76189d338ab3))

## [1.31.0](https://github.com/xiangnan0811/houfeng/compare/v1.30.5...v1.31.0) (2026-12-04)


### Features

* **records:** add archive and unarchive actions ([#664](https://github.com/xiangnan0811/houfeng/issues/664)) ([cdb14d1](https://github.com/xiangnan0811/houfeng/commit/cdb14d12b9b145c24f61aaea1b1787fb9b0a33e1))


### Documentation

* **agent:** state product scope and complexity budget ([#662](https://github.com/xiangnan0811/houfeng/issues/662)) ([f0c7636](https://github.com/xiangnan0811/houfeng/commit/f0c7636a0caa357331671b193e7b11c9ac424c79))

## [1.30.5](https://github.com/xiangnan0811/houfeng/compare/v1.30.4...v1.30.5) (2026-12-03)


### Bug Fixes

* **deploy:** simplify managed boot and report CI cleanup failures ([#660](https://github.com/xiangnan0811/houfeng/issues/660)) ([4de26e8](https://github.com/xiangnan0811/houfeng/commit/4de26e80647b20e00767b43c4a9e0ca094e135ef))

## [1.30.4](https://github.com/xiangnan0811/houfeng/compare/v1.30.3...v1.30.4) (2026-12-03)


### Bug Fixes

* **deploy:** recover managed local Compose after reboot ([#659](https://github.com/xiangnan0811/houfeng/issues/659)) ([7b57366](https://github.com/xiangnan0811/houfeng/commit/7b5736614528de325de526b6adddd73895b71271))


### Documentation

* **agent:** record online upgrade validation lessons ([#657](https://github.com/xiangnan0811/houfeng/issues/657)) ([48489de](https://github.com/xiangnan0811/houfeng/commit/48489dead30813716887dea256d42f521c882324))

## [1.30.3](https://github.com/xiangnan0811/houfeng/compare/v1.30.2...v1.30.3) (2026-12-02)


### Bug Fixes

* **agent:** wait for retrofit startup ([#655](https://github.com/xiangnan0811/houfeng/issues/655)) ([6eff2e8](https://github.com/xiangnan0811/houfeng/commit/6eff2e828d5b292c6dde1ebd1c7ec851a6cc319d))

## [1.30.2](https://github.com/xiangnan0811/houfeng/compare/v1.30.1...v1.30.2) (2026-12-02)


### Bug Fixes

* **agent:** enable online upgrades by default ([#653](https://github.com/xiangnan0811/houfeng/issues/653)) ([fcaaea1](https://github.com/xiangnan0811/houfeng/commit/fcaaea16291b9db84133e72c5956399c6b967f24))

## [1.30.1](https://github.com/xiangnan0811/houfeng/compare/v1.30.0...v1.30.1) (2026-12-02)


### Bug Fixes

* **deploy:** continue recovered attachment storage on upgrade ([#651](https://github.com/xiangnan0811/houfeng/issues/651)) ([3b2c978](https://github.com/xiangnan0811/houfeng/commit/3b2c9783aaa31c5f0498433ad5303483581d9dfd))

## [1.30.0](https://github.com/xiangnan0811/houfeng/compare/v1.29.1...v1.30.0) (2026-12-02)


### Features

* **agent:** support online upgrades ([ef9d748](https://github.com/xiangnan0811/houfeng/commit/ef9d74869634321ececcea2084e4a52eea761570))

## [1.29.1](https://github.com/xiangnan0811/houfeng/compare/v1.29.0...v1.29.1) (2026-12-01)


### Bug Fixes

* **monitoring:** sample uplink rates and reduce incident reads ([#648](https://github.com/xiangnan0811/houfeng/issues/648)) ([25287a1](https://github.com/xiangnan0811/houfeng/commit/25287a1d77ecb3502f55314751fe6b9859d37e3c))


### Documentation

* apply workbench release retrospective improvements ([#646](https://github.com/xiangnan0811/houfeng/issues/646)) ([f2846c4](https://github.com/xiangnan0811/houfeng/commit/f2846c4d5eb7d6d18461cc275c00939d9fbf149b))

## [1.29.0](https://github.com/xiangnan0811/houfeng/compare/v1.28.3...v1.29.0) (2026-11-30)


### Features

* **web:** redesign the operations workbench ([#644](https://github.com/xiangnan0811/houfeng/issues/644)) ([7ae5abc](https://github.com/xiangnan0811/houfeng/commit/7ae5abc4e909203cfbade1e0c4ab2a81eb6b50ce))

## [1.28.3](https://github.com/xiangnan0811/houfeng/compare/v1.28.2...v1.28.3) (2026-11-28)


### Bug Fixes

* preserve VPS archive timing and Records sync across idle connections ([#642](https://github.com/xiangnan0811/houfeng/issues/642)) ([1c6eb40](https://github.com/xiangnan0811/houfeng/commit/1c6eb40a37ba2d4340fadbdeb0ac9afb1feab19f))

## [1.28.2](https://github.com/xiangnan0811/houfeng/compare/v1.28.1...v1.28.2) (2026-11-28)


### Bug Fixes

* **monitoring:** speed up runtime summaries and 24-hour trends ([#640](https://github.com/xiangnan0811/houfeng/issues/640)) ([fab0ef9](https://github.com/xiangnan0811/houfeng/commit/fab0ef9cdf5145ca5837556ada6807128ab7f0b4))

## [1.28.1](https://github.com/xiangnan0811/houfeng/compare/v1.28.0...v1.28.1) (2026-11-27)


### Bug Fixes

* restore monitoring retention and support consecutive cold upgrades ([#638](https://github.com/xiangnan0811/houfeng/issues/638)) ([b7f339b](https://github.com/xiangnan0811/houfeng/commit/b7f339bdd2fc8083306cd5623995ac7741b88c89))

## [1.28.0](https://github.com/xiangnan0811/houfeng/compare/v1.27.5...v1.28.0) (2026-11-18)


### Features

* **g2:** deliver workline 00 ordinary Compose upgrade and sync main ([d2b78b1](https://github.com/xiangnan0811/houfeng/commit/d2b78b1fd4458ecbbcf694bc0d6508ada0bcd831))
* **g2:** retain bounded owner settlement evidence ([ad460e2](https://github.com/xiangnan0811/houfeng/commit/ad460e207bf6d2f7b58e6e08a7c2389b8454ee70))


### Bug Fixes

* **records:** restore restricted V1 deletion continuation ([d6bacc7](https://github.com/xiangnan0811/houfeng/commit/d6bacc706ccd81f6480a1751e9217bc861be0716))

## [1.27.5](https://github.com/xiangnan0811/houfeng/compare/v1.27.4...v1.27.5) (2026-10-27)


### Bug Fixes

* **attachments:** fence imports against exact-version GC ([7d2f5cf](https://github.com/xiangnan0811/houfeng/commit/7d2f5cf6cf00ab63a8442f70c77e25d35c463733))
* **attachments:** fence imports against exact-version GC ([fd1326e](https://github.com/xiangnan0811/houfeng/commit/fd1326e3e819afdf68a66ab3575040113c688a4e))
* **web:** align probe deletion confirmation and contract docs ([ec38a48](https://github.com/xiangnan0811/houfeng/commit/ec38a48d3538735ee343698d7ed5b4ecfeb4ad12))
* **web:** align probe deletion confirmation and contract docs ([d109d89](https://github.com/xiangnan0811/houfeng/commit/d109d892d4172331c70c7ad4901fecd26746407b))


### Documentation

* require independent GPT review and make Grok optional ([8f75ece](https://github.com/xiangnan0811/houfeng/commit/8f75eceb9e38dcce51217b7fb07cdb0f745312df))
* require independent GPT review and make Grok optional ([46e293e](https://github.com/xiangnan0811/houfeng/commit/46e293efdc17842c0c55298c139695ddd5244bbb))

## [1.27.4](https://github.com/xiangnan0811/houfeng/compare/v1.27.3...v1.27.4) (2026-10-18)


### Bug Fixes

* **agent:** bound replay storage and stabilize ingestion ([#629](https://github.com/xiangnan0811/houfeng/issues/629)) ([c64d0e3](https://github.com/xiangnan0811/houfeng/commit/c64d0e3bdce73087605155bde89d593b7e37b5f4))

## [1.27.3](https://github.com/xiangnan0811/houfeng/compare/v1.27.2...v1.27.3) (2026-10-17)


### Bug Fixes

* **ci:** preserve required catalog checks for light candidates ([#628](https://github.com/xiangnan0811/houfeng/issues/628)) ([830a5b0](https://github.com/xiangnan0811/houfeng/commit/830a5b0fca46b8f10b19b4f2486eb7ef887c916e))


### CI

* align local gates and reduce redundant checks ([#626](https://github.com/xiangnan0811/houfeng/issues/626)) ([e9b2713](https://github.com/xiangnan0811/houfeng/commit/e9b2713054a2615749c850fb07a97fe756f17bf0))

## [1.27.2](https://github.com/xiangnan0811/houfeng/compare/v1.27.1...v1.27.2) (2026-10-16)


### Bug Fixes

* **web:** clarify IP quality history and collection feedback ([#623](https://github.com/xiangnan0811/houfeng/issues/623)) ([6e68352](https://github.com/xiangnan0811/houfeng/commit/6e683521b5442b51c39da9a73cbde6137a9754f4))

## [1.27.1](https://github.com/xiangnan0811/houfeng/compare/v1.27.0...v1.27.1) (2026-10-16)


### Bug Fixes

* **ip-quality:** preserve report context and harden collection lifecycle ([#621](https://github.com/xiangnan0811/houfeng/issues/621)) ([b26bb66](https://github.com/xiangnan0811/houfeng/commit/b26bb669aa1730542f4988a1067deab33acb5899))

## [1.27.0](https://github.com/xiangnan0811/houfeng/compare/v1.26.4...v1.27.0) (2026-10-15)


### Features

* **ip-quality:** deliver trustworthy reports and selective collection ([#617](https://github.com/xiangnan0811/houfeng/issues/617)) ([f446ee8](https://github.com/xiangnan0811/houfeng/commit/f446ee8c27808059bf758ea2a22a984d4947053a))


### Bug Fixes

* **migrate:** validate canonical ACL tuples without redundant sorting ([#619](https://github.com/xiangnan0811/houfeng/issues/619)) ([d5fccbe](https://github.com/xiangnan0811/houfeng/commit/d5fccbeb65b4dddeba62e28aa6f9bce4e985f9aa))

## [1.26.4](https://github.com/xiangnan0811/houfeng/compare/v1.26.3...v1.26.4) (2026-10-14)


### Bug Fixes

* **ip-quality:** collect independent dual-stack reports with trustworthy evidence ([#615](https://github.com/xiangnan0811/houfeng/issues/615)) ([38cc1cf](https://github.com/xiangnan0811/houfeng/commit/38cc1cf7fbcd3a5e100746a23325c1dce6486979))

## [1.26.3](https://github.com/xiangnan0811/houfeng/compare/v1.26.2...v1.26.3) (2026-10-14)


### Bug Fixes

* **ip-quality:** restore bounded anonymous collection and truthful risk reporting ([#613](https://github.com/xiangnan0811/houfeng/issues/613)) ([db575aa](https://github.com/xiangnan0811/houfeng/commit/db575aa5cf8560d7288db8f132892357b05d2562))

## [1.26.2](https://github.com/xiangnan0811/houfeng/compare/v1.26.1...v1.26.2) (2026-10-13)


### Bug Fixes

* **settings:** unify deployment defaults and persisted overrides ([#611](https://github.com/xiangnan0811/houfeng/issues/611)) ([adf5c92](https://github.com/xiangnan0811/houfeng/commit/adf5c921ab14ee02dace43da184c0bc35cd326ca))

## [1.26.1](https://github.com/xiangnan0811/houfeng/compare/v1.26.0...v1.26.1) (2026-10-13)


### Bug Fixes

* **监控：** 所有趋势窗口自动刷新可信在线证据，修复详情页长期停留后误报心跳超时；24h、7d、30d 图表保持所选历史快照。([#609](https://github.com/xiangnan0811/houfeng/pull/609))
* **监控：** 在线证据中断时明确标记上次读取结果并提供手动重试；已建立证据流的连接支持自动重连。

## [1.26.0](https://github.com/xiangnan0811/houfeng/compare/v1.25.0...v1.26.0) (2026-10-12)


### Features

* **subscriptions:** 回补补录月份的历史月末汇率 ([f64106f](https://github.com/xiangnan0811/houfeng/commit/f64106fce1e89239939ab512e3e5a375fa6824c8))
* **subscriptions:** 回补补录月份的历史月末汇率，成本趋势不再只能估算 ([bd6b148](https://github.com/xiangnan0811/houfeng/commit/bd6b1484f204b0d8ef154c297a2d5f0c9ab89302))

## [1.25.0](https://github.com/xiangnan0811/houfeng/compare/v1.24.0...v1.25.0) (2026-10-12)


### Features

* **vps:** 表格视图显示当前监控实例状态 ([86d2dc2](https://github.com/xiangnan0811/houfeng/commit/86d2dc2524ca9b6c839025aca8a7346a5c3d4b90))
* **vps:** 表格视图显示当前监控实例状态，区分未关联、未收到心跳、失联与暂停 ([4d31248](https://github.com/xiangnan0811/houfeng/commit/4d3124808f1cedd39c35b3dfb9b9ee7429c34bf4))

## [1.24.0](https://github.com/xiangnan0811/houfeng/compare/v1.23.1...v1.24.0) (2026-10-10)


### Features

* **ux:** 按确认的术语对照表改写资产决策、工作台与 VPS 文案 ([77aa9d5](https://github.com/xiangnan0811/houfeng/commit/77aa9d540a1bb1720339c3921afbb8d954877b87))
* **ux:** 按确认的术语对照表改写资产决策、工作台与 VPS 文案 ([0a83162](https://github.com/xiangnan0811/houfeng/commit/0a8316295472eda20db0cd82c32014731c817235))
* **vps:** 手机宽度的表格视图改为紧凑卡片 ([297f44a](https://github.com/xiangnan0811/houfeng/commit/297f44aba285b48fcbf5a1c43713b666015782b2))
* **vps:** 手机宽度的表格视图改为紧凑卡片 ([20183ae](https://github.com/xiangnan0811/houfeng/commit/20183ae5bca5742b124efb8d78d2d20b01a7ec44))


### Bug Fixes

* **ux:** 回读徽章与风险副标统一用词，工作台零计数保留完整读屏句 ([8adc104](https://github.com/xiangnan0811/houfeng/commit/8adc10464a703b3a9e247c42cbd49137d66d33c1))
* **ux:** 回读等待态与两份计数摘要统一用词，合同说明概览副标是汇总计数 ([9603d8a](https://github.com/xiangnan0811/houfeng/commit/9603d8a1eeff0a9565813fab3e13e49fe3689d16))
* **vps:** 展开区空规格弱化显示并按分隔符分段，紧凑卡片回归改为可见性断言 ([0b2da6d](https://github.com/xiangnan0811/houfeng/commit/0b2da6d1cc44211636cb3ed5c33f0527d6ac9414))
* **vps:** 紧凑卡片显示续费价，展开区在手机上补回规格，回归锁住卡片上的提示 ([a37a1d4](https://github.com/xiangnan0811/houfeng/commit/a37a1d4e0f17e3e136a6d7f6795dfe3a4c0b33cd))


### Documentation

* **asset-decisions:** 写明缺少回读字段时列表不显示徽章、详情写等待核对结果 ([e3a1707](https://github.com/xiangnan0811/houfeng/commit/e3a1707b7b32941c5369a14e55ee7fb2dc360219))

## [1.23.1](https://github.com/xiangnan0811/houfeng/compare/v1.23.0...v1.23.1) (2026-10-10)


### Bug Fixes

* **monitoring:** 资料编辑改用独立的 metadata_updated_at 作为 If-Match 令牌 ([29a83ab](https://github.com/xiangnan0811/houfeng/commit/29a83ab045810390f58f7ea4738184e1a1a59272))
* **monitoring:** 资料编辑改用独立的资料令牌，心跳不再导致保存冲突 ([8735926](https://github.com/xiangnan0811/houfeng/commit/8735926e162cf4be6a9fcda223ab70d48a922d04))


### Documentation

* **design:** 记录术语对照表、历史汇率回补、B1 与 D1/D2 的确认结论 ([48c5e02](https://github.com/xiangnan0811/houfeng/commit/48c5e026d16fee7a4c206a5642aaad044117176b))

## [1.23.0](https://github.com/xiangnan0811/houfeng/compare/v1.22.0...v1.23.0) (2026-10-09)


### Features

* **filters:** 监控列表窄屏筛选收起为“筛选 (N)” ([b05b73b](https://github.com/xiangnan0811/houfeng/commit/b05b73b33f98dd3ae5518794fc52d702e7f24ab6))
* **filters:** 监控列表窄屏筛选收起为“筛选 (N)”，搜索与已生效筛选常驻 ([60872c4](https://github.com/xiangnan0811/houfeng/commit/60872c462327e28b44f1092537e3e2e605efd02c))
* **ux:** 统一列表级空状态，VPS 空库改为单一首次使用状态 ([acfada7](https://github.com/xiangnan0811/houfeng/commit/acfada7c60dd1ee8099145b6e4d048db24390a8e))
* **ux:** 统一列表级空状态，VPS 空库改为单一首次使用状态 ([a284879](https://github.com/xiangnan0811/houfeng/commit/a284879798527d071b2aa0ee3144ecc6b29a7ccd))


### Bug Fixes

* **filters:** 窄屏筛选计数口径写入合同，补 chip 清除、键盘展开与高度回归 ([d5bced9](https://github.com/xiangnan0811/houfeng/commit/d5bced99c2a946016978bc7c628d12549adbf9ca))


### Documentation

* **ux:** 保留未合并的 C2 条目，理顺 VPS 筛选为空的窗格例外与空库描述 ([0b617b7](https://github.com/xiangnan0811/houfeng/commit/0b617b7216c789995446dc6a201c3aaa0e6d0cc9))

## [1.22.0](https://github.com/xiangnan0811/houfeng/compare/v1.21.0...v1.22.0) (2026-10-09)


### Features

* **dashboard:** 观测证据写出监控覆盖，单栏时即将续费排在证据之前 ([761547f](https://github.com/xiangnan0811/houfeng/commit/761547ff182241f1d3a43d13cd89e1906fb32507))
* **dashboard:** 观测证据写出监控覆盖，单栏时即将续费排在证据之前 ([c3131eb](https://github.com/xiangnan0811/houfeng/commit/c3131eb015d5ae95ac6ed6901f64ca691d311376))
* **sidebar:** 尚无观测与观测过期改为入口探测上的分类徽标 ([406bfd6](https://github.com/xiangnan0811/houfeng/commit/406bfd696de50c3b982671d9fc0336d0e3b1b4ab))
* **sidebar:** 尚无观测与观测过期改为入口探测上的分类徽标，导航条目固定 ([7cd74ac](https://github.com/xiangnan0811/houfeng/commit/7cd74acc81140a1b7f06666b1aaf72030f4bb3cb))


### Bug Fixes

* **sidebar:** 徽标计数超过两位显示 99+，入口探测整行只由行容器绘制背景 ([7ed6176](https://github.com/xiangnan0811/houfeng/commit/7ed617626591ed041bbbbf91d83031f01bb37344))

## [1.21.0](https://github.com/xiangnan0811/houfeng/compare/v1.20.1...v1.21.0) (2026-10-09)


### Features

* **subscriptions:** VPS 范围新增订阅支持名称 ([e2b2e91](https://github.com/xiangnan0811/houfeng/commit/e2b2e91dd784d0f29a8fb0a48bcb401a577b8d1c))
* **subscriptions:** VPS 范围新增订阅支持名称，默认沿用 VPS 名称 ([2f20a3a](https://github.com/xiangnan0811/houfeng/commit/2f20a3a182ad3c26a76bf35068f7e9217c1f0c94))
* **targets:** 创建目标时可显式给监控实例加上执行标签 ([93e3f26](https://github.com/xiangnan0811/houfeng/commit/93e3f26163d1bbd572f3464b703a36709471f037))
* **targets:** 创建目标时可显式给监控实例加上执行标签 ([cbab710](https://github.com/xiangnan0811/houfeng/commit/cbab7108b0c14dec0706385931c4a71edd6dcb8e))


### Bug Fixes

* **targets:** 加标签写入前重读实例并在冲突时重试，补确认态焦点与读屏说明 ([e4dabbf](https://github.com/xiangnan0811/houfeng/commit/e4dabbf562fd02efb3e1bb3dc6e80767023002da))
* **targets:** 加标签区在实例列表读到后保持挂载，区分版本冲突与实例已归档 ([233c6f5](https://github.com/xiangnan0811/houfeng/commit/233c6f560659b9325db47fb4f7046c0cd15ec338))
* **targets:** 待确认的加标签操作随完整执行标签与运行状态作废 ([24eb7ce](https://github.com/xiangnan0811/houfeng/commit/24eb7ce30e96e1986cb717e9bbf7f9a470513fc7))
* **targets:** 执行标签或运行状态变化后作废待确认的加标签操作 ([9b005d5](https://github.com/xiangnan0811/houfeng/commit/9b005d57c31a40b9fe482d2873278be7dccba867))

## [1.20.1](https://github.com/xiangnan0811/houfeng/compare/v1.20.0...v1.20.1) (2026-10-09)


### Bug Fixes

* **ux:** 窄屏运行观测去掉空行、资产判断大字对齐标题、开始日期一键填今天 ([0d9a90d](https://github.com/xiangnan0811/houfeng/commit/0d9a90dd7332b6434b2742d15f4021467cf5db2a))
* **ux:** 记录体验走查后续事项并完成合同内小修复 ([50e245e](https://github.com/xiangnan0811/houfeng/commit/50e245e15a5e2cf3397aece18b74a4977c062658))
* **ux:** 运行观测固定列索引，开始日期测试钉住时区，修正后续事项文档依据 ([7fcb803](https://github.com/xiangnan0811/houfeng/commit/7fcb8037db873ad1864df8d73650419003902919))


### Documentation

* **design:** 记录体验走查后续事项与已定方案 ([221bf8e](https://github.com/xiangnan0811/houfeng/commit/221bf8e483ab999d4682f8e4d74c4ed4ce4df165))

## [1.20.0](https://github.com/xiangnan0811/houfeng/compare/v1.19.0...v1.20.0) (2026-10-09)


### Features

* **ux:** 简化接入与录入流程，收敛开发者用语与内部 ID ([014ea68](https://github.com/xiangnan0811/houfeng/commit/014ea68af9182224988ab4f3c7f08dad5c638922))
* **ux:** 逾期续费、补录成本趋势、失联表达与探测执行者引导 ([967bc45](https://github.com/xiangnan0811/houfeng/commit/967bc45e03a7c39f31d32615083781dd5df24d15))


### Bug Fixes

* **subscriptions:** 补录外币月份按此后最早汇率估算，不再整段不画趋势 ([05b1f65](https://github.com/xiangnan0811/houfeng/commit/05b1f65850ada6ac80e8f555dc975477a4764eba))
* **ux:** 修正未来时间、地址校验与标签输入等走查问题 ([2f1bae2](https://github.com/xiangnan0811/houfeng/commit/2f1bae23ec1a86f1a5f0a58c278f3d05a6212d06))
* **ux:** 修正走查发现的视觉缺陷 ([f0d8362](https://github.com/xiangnan0811/houfeng/commit/f0d8362af6ea01e0a13e6e020a3a00ca0e1fc4bf))
* **ux:** 落实 v1.19.0 体验走查修复 ([040783b](https://github.com/xiangnan0811/houfeng/commit/040783b75240c6e2cd923c7401e9f77e5f476e39))

## [1.19.0](https://github.com/xiangnan0811/houfeng/compare/v1.18.0...v1.19.0) (2026-10-09)


### Features

* **monitoring:** track target observation freshness ([#584](https://github.com/xiangnan0811/houfeng/issues/584)) ([de511c0](https://github.com/xiangnan0811/houfeng/commit/de511c06bd80c18c1219e31d045d6a7787a3b294))

## [1.18.0](https://github.com/xiangnan0811/houfeng/compare/v1.17.0...v1.18.0) (2026-10-08)


### Features

* 完善用户全链路体验与 Records 权限管理 ([afd37a4](https://github.com/xiangnan0811/houfeng/commit/afd37a4f6fa5d90aeb902bd3b468a3af1b75de7d))
* 完善用户全链路体验与 Records 权限管理 ([b31681e](https://github.com/xiangnan0811/houfeng/commit/b31681e3109006568592693b8a79107f64a1e1f8))

## [1.17.0](https://github.com/xiangnan0811/houfeng/compare/v1.16.1...v1.17.0) (2026-10-06)


### Features

* **records:** 记录工作区接入证据采集 ([3176a8d](https://github.com/xiangnan0811/houfeng/commit/3176a8d5a79e199adf46a389fe086e4198d63940))
* **records:** 记录工作区接入证据采集 ([b0de6f4](https://github.com/xiangnan0811/houfeng/commit/b0de6f43cdbaaa4d98975253e3b137a06847a6f8))

## [1.16.1](https://github.com/xiangnan0811/houfeng/compare/v1.16.0...v1.16.1) (2026-10-06)


### Bug Fixes

* **evidence:** 证据预览与带证据发布返回可区分的错误 ([3cba5aa](https://github.com/xiangnan0811/houfeng/commit/3cba5aa3480db0965ceb5bc58dc89e8248154f74))
* **evidence:** 证据预览与带证据发布返回可区分的错误 ([888da5c](https://github.com/xiangnan0811/houfeng/commit/888da5cb48366250c7a9f9d9c6f501b10d9ad567))

## [1.16.0](https://github.com/xiangnan0811/houfeng/compare/v1.15.12...v1.16.0) (2026-10-06)


### Features

* **records:** 运维记录接入附件上传、预览与下载 ([7b549e1](https://github.com/xiangnan0811/houfeng/commit/7b549e18aa97e391577dc353a02eccc98c15b144))
* **records:** 运维记录接入附件上传、预览与下载 ([a2c62dd](https://github.com/xiangnan0811/houfeng/commit/a2c62dd9a6bf1eef5f5f455c089a36b679c3d338))

## [1.15.12](https://github.com/xiangnan0811/houfeng/compare/v1.15.11...v1.15.12) (2026-10-06)


### Bug Fixes

* **records:** 丢弃与发布草稿时释放草稿名下的附件 ([80834b7](https://github.com/xiangnan0811/houfeng/commit/80834b7224d3c54fa87be1aa6802756cb9f90b1e))
* **records:** 丢弃与发布草稿时释放草稿名下的附件 ([b53132f](https://github.com/xiangnan0811/houfeng/commit/b53132f2294933d4897156155a0a18b4dbdea2c4))

## [1.15.11](https://github.com/xiangnan0811/houfeng/compare/v1.15.10...v1.15.11) (2026-10-06)


### Bug Fixes

* **records:** 修订冲突解决后原子改基准再发布 ([c41424b](https://github.com/xiangnan0811/houfeng/commit/c41424b488fdd59538e355775fe7d003d03b4df6))
* **records:** 修订冲突解决后原子改基准再发布 ([faf1f36](https://github.com/xiangnan0811/houfeng/commit/faf1f365c038e06fc2e4539d2b7d06aa110f1da1))

## [1.15.10](https://github.com/xiangnan0811/houfeng/compare/v1.15.9...v1.15.10) (2026-10-06)


### Bug Fixes

* **records:** 发布修订时保留基准修订的全部证据 ([2e5591b](https://github.com/xiangnan0811/houfeng/commit/2e5591b332607cc6228e53a64b052cf0d145e826))
* **records:** 发布修订时保留基准修订的全部证据 ([620982c](https://github.com/xiangnan0811/houfeng/commit/620982c12d2e153e85910b1a9b50555696be15a8))

## [1.15.9](https://github.com/xiangnan0811/houfeng/compare/v1.15.8...v1.15.9) (2026-10-05)


### Bug Fixes

* **monitoring:** correct resource pressure windows and severity selection ([#568](https://github.com/xiangnan0811/houfeng/issues/568)) ([bc8701f](https://github.com/xiangnan0811/houfeng/commit/bc8701ff59d3d3d21505cd88ac6dba7e87cf2134))

## [1.15.8](https://github.com/xiangnan0811/houfeng/compare/v1.15.7...v1.15.8) (2026-10-05)


### Bug Fixes

* **monitoring:** correct CPU counters and preserve sampling validity ([#566](https://github.com/xiangnan0811/houfeng/issues/566)) ([81beeb4](https://github.com/xiangnan0811/houfeng/commit/81beeb4da07bcde0b5a742c8a6200427b42c2cd7))

## [1.15.7](https://github.com/xiangnan0811/houfeng/compare/v1.15.6...v1.15.7) (2026-10-05)


### Bug Fixes

* **subscriptions:** preserve monthly overview amount completeness ([#564](https://github.com/xiangnan0811/houfeng/issues/564)) ([0d2a1d5](https://github.com/xiangnan0811/houfeng/commit/0d2a1d53cb136de5d3fc0558c6d990dc57434867))

## [1.15.6](https://github.com/xiangnan0811/houfeng/compare/v1.15.5...v1.15.6) (2026-10-05)


### Bug Fixes

* **subscriptions:** preserve budget currency and unknown spend semantics ([#562](https://github.com/xiangnan0811/houfeng/issues/562)) ([34056cc](https://github.com/xiangnan0811/houfeng/commit/34056cca61926b97b3757ecf3a21fcfa33c7338c))

## [1.15.5](https://github.com/xiangnan0811/houfeng/compare/v1.15.4...v1.15.5) (2026-10-04)


### Bug Fixes

* preserve IP snapshots, revoke runtime streams, and migrate absent settings ([#560](https://github.com/xiangnan0811/houfeng/issues/560)) ([401d1bc](https://github.com/xiangnan0811/houfeng/commit/401d1bc49806973f47882b8ab82e7cc802a700f7))

## [1.15.4](https://github.com/xiangnan0811/houfeng/compare/v1.15.3...v1.15.4) (2026-10-04)


### Bug Fixes

* **ip-quality:** preserve sync metadata and normalize address identity ([#558](https://github.com/xiangnan0811/houfeng/issues/558)) ([fbbb954](https://github.com/xiangnan0811/houfeng/commit/fbbb954de8a66b4fd944b9936862f187178e5bb7))

## [1.15.3](https://github.com/xiangnan0811/houfeng/compare/v1.15.2...v1.15.3) (2026-10-03)


### Bug Fixes

* **ip-quality:** restore IPQuery and require reliable service evidence ([#556](https://github.com/xiangnan0811/houfeng/issues/556)) ([dddadc2](https://github.com/xiangnan0811/houfeng/commit/dddadc20eb29731a1160e889afea212cd8246977))

## [1.15.2](https://github.com/xiangnan0811/houfeng/compare/v1.15.1...v1.15.2) (2026-10-03)


### Bug Fixes

* harden authentication, attachment delivery and IP quality evidence ([#554](https://github.com/xiangnan0811/houfeng/issues/554)) ([9505995](https://github.com/xiangnan0811/houfeng/commit/95059955a505195a5ff064b509142381270dce1e))

## [1.15.1](https://github.com/xiangnan0811/houfeng/compare/v1.15.0...v1.15.1) (2026-10-02)


### Bug Fixes

* IP 质量服务卡片显示中文失败原因并清理旧 VPS 概览死代码 ([a19550f](https://github.com/xiangnan0811/houfeng/commit/a19550fb63d76086f365dd4c4c2f4354d13d13c8))
* IP 质量服务卡片显示中文失败原因并清理旧 VPS 概览死代码 ([9d9924f](https://github.com/xiangnan0811/houfeng/commit/9d9924f39f9ead820d72a42e2594969f3c4a07cb))

## [1.15.0](https://github.com/xiangnan0811/houfeng/compare/v1.14.0...v1.15.0) (2026-10-02)


### Features

* 重构设置订阅页为紧凑成本字段与独立保存的月预算 ([ec2fc28](https://github.com/xiangnan0811/houfeng/commit/ec2fc28b089a16f91739a77546b95029fb1e7982))
* 重构设置订阅页为紧凑成本字段与独立保存的月预算 ([77ea15e](https://github.com/xiangnan0811/houfeng/commit/77ea15e1d82399122258395abf083683b9f67c8a))

## [1.14.0](https://github.com/xiangnan0811/houfeng/compare/v1.13.0...v1.14.0) (2026-10-02)


### Features

* 重构资产决策次级工作区为卡片与单行扫描列表 ([54a9d37](https://github.com/xiangnan0811/houfeng/commit/54a9d37d99be4b2a886b92f200342259b58f654f))
* 重构资产决策次级工作区为卡片与单行扫描列表 ([8fae179](https://github.com/xiangnan0811/houfeng/commit/8fae179ccb5cb642f11bcfe4f6be7a3a087f058d))

## [1.13.0](https://github.com/xiangnan0811/houfeng/compare/v1.12.0...v1.13.0) (2026-10-02)


### Features

* 重构订阅成本洞察并按本地日历计算续费剩余天数 ([7662994](https://github.com/xiangnan0811/houfeng/commit/7662994ee9a4045ff638caf9124cecf702f259dc))
* 重构订阅成本洞察并按本地日历计算续费剩余天数 ([14040e1](https://github.com/xiangnan0811/houfeng/commit/14040e15a5dfc4a65285eeb96cc7fccf2705d3fb))

## [1.12.0](https://github.com/xiangnan0811/houfeng/compare/v1.11.0...v1.12.0) (2026-10-01)


### Features

* 统一主体工作区页头与时间线版式 ([2c3830c](https://github.com/xiangnan0811/houfeng/commit/2c3830ce8551e35b5e0d4861c48f8364fc0f95bd))
* 统一主体工作区页头与时间线版式 ([7943d1e](https://github.com/xiangnan0811/houfeng/commit/7943d1e3759773e119ca8cd85a89bb1e58192b98))

## [1.11.0](https://github.com/xiangnan0811/houfeng/compare/v1.10.0...v1.11.0) (2026-10-01)


### Features

* 重做证据快照阅读页 ([399890a](https://github.com/xiangnan0811/houfeng/commit/399890a9e3e10d54da84e43e79f297601a1e7e94))
* 重做证据快照阅读页 ([b0705be](https://github.com/xiangnan0811/houfeng/commit/b0705be9a059326bcbadcffd37d16c7dbd42164b))

## [1.10.0](https://github.com/xiangnan0811/houfeng/compare/v1.9.0...v1.10.0) (2026-09-30)


### Features

* 重做运维记录工作区与横向比较工作台 ([57954e5](https://github.com/xiangnan0811/houfeng/commit/57954e518f2448f2e5e4da31f5ee60f7e239361b))
* 重做运维记录工作区与横向比较工作台 ([e018135](https://github.com/xiangnan0811/houfeng/commit/e018135d179b0d71a0e28be813e4f1cb0e9e1b35))


### Bug Fixes

* 导出导入面板命令恢复 44px 触控尺寸 ([5216a9a](https://github.com/xiangnan0811/houfeng/commit/5216a9a8bc48ae098ca47e9c1cca662708d1bd89))
* 导出导入面板命令恢复 44px 触控尺寸 ([688638c](https://github.com/xiangnan0811/houfeng/commit/688638ccd34bd5dedfc90af2add2c785dc3c9217))

## [1.9.0](https://github.com/xiangnan0811/houfeng/compare/v1.8.1...v1.9.0) (2026-09-30)


### Features

* IP 质量默认开启、支持立即采集并重做报告页 ([6940be4](https://github.com/xiangnan0811/houfeng/commit/6940be4e4bd144fc660ab877c36bd09f8575ac9e))
* IP 质量默认开启、支持立即采集并重做报告页 ([39a2754](https://github.com/xiangnan0811/houfeng/commit/39a2754a62a7c89a6e3ed2e8b8f99b1cc6456274))

## [1.8.1](https://github.com/xiangnan0811/houfeng/compare/v1.8.0...v1.8.1) (2026-09-30)


### Bug Fixes

* 决定不续费的 VPS 不再提示续费临近，改为核对服务商自动续费 ([0dcc289](https://github.com/xiangnan0811/houfeng/commit/0dcc289682a493f49f5fb478bf96b3e841e1134b))
* 决定不续费的 VPS 不再提示续费临近，改为核对服务商自动续费 ([2b19f2b](https://github.com/xiangnan0811/houfeng/commit/2b19f2bd8ec500da0614a4a0ca02bd2059ffc44b))

## [1.8.0](https://github.com/xiangnan0811/houfeng/compare/v1.7.0...v1.8.0) (2026-09-30)


### Features

* **web:** 平板与手机布局：侧栏平板默认收起、窄屏页头/设置堆叠、窄卡片与检查器自适应、手机顶栏搜索收起 ([98cb48c](https://github.com/xiangnan0811/houfeng/commit/98cb48c49d20366a53547cf5abfeb001f2dda148))
* **web:** 平板与手机布局第一批：侧栏平板默认收起、窄屏页头与设置行堆叠、窄卡片与检查器自适应 ([56a5e41](https://github.com/xiangnan0811/houfeng/commit/56a5e4194e4915213c1f9c2c2c36f49286731416))
* **web:** 手机顶栏搜索收起为放大镜，聚焦时铺满顶栏 ([a391399](https://github.com/xiangnan0811/houfeng/commit/a3913994ecbf212f689428321aa06b02655fa7e2))

## [1.7.0](https://github.com/xiangnan0811/houfeng/compare/v1.6.0...v1.7.0) (2026-09-29)


### Features

* **web:** 运维记录与 VPS 活动筛选统一为筛选胶囊 ([5354eaa](https://github.com/xiangnan0811/houfeng/commit/5354eaa31319ab6c6b738a9afde89dd8b75418d2))
* **web:** 运维记录与 VPS 活动筛选统一为筛选胶囊 ([cb3f99b](https://github.com/xiangnan0811/houfeng/commit/cb3f99b9e9f9deb54c443a22d03c292afd354e8b))

## [1.6.0](https://github.com/xiangnan0811/houfeng/compare/v1.5.0...v1.6.0) (2026-09-29)


### Features

* **web:** 服务商、命令审计与记录收件箱页面整理，宽表滚动提示改为按需显示 ([a10b8ad](https://github.com/xiangnan0811/houfeng/commit/a10b8ad621220c7928add250857a720f78673730))
* **web:** 服务商、命令审计与记录收件箱页面整理，宽表滚动提示改为按需显示 ([ca2765b](https://github.com/xiangnan0811/houfeng/commit/ca2765b104aee116ebced56e701a1bcf66df7d64))
* **web:** 设置页主题色板预览，资产决策无待办时保持安静并统一辅助入口样式 ([233c43f](https://github.com/xiangnan0811/houfeng/commit/233c43f456c48429f1a4e8663cbd6298379cd4c8))
* **web:** 设置页主题色板预览，资产决策无待办时保持安静并统一辅助入口样式 ([da6a9ee](https://github.com/xiangnan0811/houfeng/commit/da6a9ee819df87217d592b2c6c25c8a7a683310b))

## [1.5.0](https://github.com/xiangnan0811/houfeng/compare/v1.4.0...v1.5.0) (2026-09-29)


### Features

* **web:** VPS 目录检查器未选中时汇总当前列表，选中时分组展示事实 ([605177f](https://github.com/xiangnan0811/houfeng/commit/605177fbbea05ec17511ea61018f63565826a482))
* **web:** VPS 目录检查器未选中时汇总当前列表，选中时分组展示事实 ([547eb00](https://github.com/xiangnan0811/houfeng/commit/547eb00daf777f5f961e633b25da3031a35525dc))

## [1.4.0](https://github.com/xiangnan0811/houfeng/compare/v1.3.0...v1.4.0) (2026-09-29)


### Features

* **web:** 工作台改为指标卡与双栏布局并加入有界续费与动态预览 ([1482519](https://github.com/xiangnan0811/houfeng/commit/1482519b2067bb5e481119f3a21dae2766eaed41))
* **web:** 工作台改为指标卡与双栏布局并加入有界续费与动态预览 ([3b31d93](https://github.com/xiangnan0811/houfeng/commit/3b31d93382c75c4cfeb0badfadcca30c1eac6849))
* **web:** 筛选栏改为带维度前缀的紧凑胶囊并高亮已生效筛选 ([d392381](https://github.com/xiangnan0811/houfeng/commit/d392381af776e294e4b6612c0abcb7446465f807))
* **web:** 筛选栏改为带维度前缀的紧凑胶囊并高亮已生效筛选 ([e0e1fda](https://github.com/xiangnan0811/houfeng/commit/e0e1fdae71a7c353c2bc128275efbc493e0fd42e))

## [1.3.0](https://github.com/xiangnan0811/houfeng/compare/v1.2.0...v1.3.0) (2026-09-29)


### Features

* **web:** 侧栏分组常驻展开并补齐搜索快捷键提示与窄屏外壳 ([c3a9397](https://github.com/xiangnan0811/houfeng/commit/c3a9397ed0b95981ad20944cd8d08037c5f61c3f))
* **web:** 侧栏分组常驻展开并补齐搜索快捷键提示与窄屏外壳 ([8bf10aa](https://github.com/xiangnan0811/houfeng/commit/8bf10aa89cabc3c5cd0d16ab9a9d96e5d4ab1d50))


### Bug Fixes

* **web:** 统一分段控件、标题区按钮、空状态与文字链接的组件视觉 ([a9b7c29](https://github.com/xiangnan0811/houfeng/commit/a9b7c293d0fe078d9204c015e99364b46ff29eb5))
* **web:** 统一分段控件、标题区按钮、空状态与文字链接的组件视觉 ([ddbaf8b](https://github.com/xiangnan0811/houfeng/commit/ddbaf8bab2562df24c8c4bd17fbd91e8e8d02105))

## [1.2.0](https://github.com/xiangnan0811/houfeng/compare/v1.1.0...v1.2.0) (2026-09-29)


### Features

* **web:** 提供候风、精密、观测台三套可切换配色并加强界面层次 ([be0869e](https://github.com/xiangnan0811/houfeng/commit/be0869e41f1af205607fc055355ef909d3dffd92))
* **web:** 提供候风、精密、观测台三套可切换配色并加强界面层次 ([93785fd](https://github.com/xiangnan0811/houfeng/commit/93785fdbe0b00d06132588fb45b61e16016f1117))


### Bug Fixes

* **web:** 修复订阅成本洞察在矮桌面视口下续费面板被归档面板覆盖 ([ce9de09](https://github.com/xiangnan0811/houfeng/commit/ce9de095ade8fc00c15955b97464d01fa112705e))
* **web:** 修复订阅成本洞察在矮桌面视口下续费面板被归档面板覆盖 ([2c583f8](https://github.com/xiangnan0811/houfeng/commit/2c583f84da608a87e4b7b9b96457cd8ce9b58975))

## [1.1.0](https://github.com/xiangnan0811/houfeng/compare/v1.0.4...v1.1.0) (2026-09-28)


### Features

* **web:** redesign archived VPS detail around post-archive use ([0c51efd](https://github.com/xiangnan0811/houfeng/commit/0c51efd6c8aa10c4fafff30c60bc2fef654034e3))
* **web:** redesign archived VPS detail around post-archive use ([d5a1802](https://github.com/xiangnan0811/houfeng/commit/d5a18029f5129a328e086666929549fb6d98b6a0))

## [1.0.4](https://github.com/xiangnan0811/houfeng/compare/v1.0.3...v1.0.4) (2026-09-28)


### Bug Fixes

* **web:** polish VPS table view and rework the archive dialog ([6481a7a](https://github.com/xiangnan0811/houfeng/commit/6481a7a26c0643f8303119660d2e3a4caa063de4))
* **web:** polish VPS table view and rework the archive dialog ([52fdd0f](https://github.com/xiangnan0811/houfeng/commit/52fdd0f5bf9d9b0c229199a3df8b7749b0b29749))

## [1.0.3](https://github.com/xiangnan0811/houfeng/compare/v1.0.2...v1.0.3) (2026-09-28)


### Bug Fixes

* **web:** keep VPS quick view detail action above the fact groups ([865cc5b](https://github.com/xiangnan0811/houfeng/commit/865cc5b8bd2ff9a64be6833fa4c82bfc4d19ef18))
* **web:** redesign VPS table view rows and quick view ([7bb3848](https://github.com/xiangnan0811/houfeng/commit/7bb38481135e8f27ee2c5806a1979fb5d875d7cf))
* **web:** redesign VPS table view rows and quick view ([6533f11](https://github.com/xiangnan0811/houfeng/commit/6533f113896221a25b0f8a79f8cb235cf0a88684))

## [1.0.2](https://github.com/xiangnan0811/houfeng/compare/v1.0.1...v1.0.2) (2026-09-28)


### Bug Fixes

* **web:** show login identity and label empty VPS usage ([54433c8](https://github.com/xiangnan0811/houfeng/commit/54433c8f941847c68268d191dfbca2fdddb51561))
* **web:** show login identity and label empty VPS usage ([b69b10b](https://github.com/xiangnan0811/houfeng/commit/b69b10b5f2d5182dbdb6ab23a24ce965f91a1078))

## [1.0.1](https://github.com/xiangnan0811/houfeng/compare/v1.0.0...v1.0.1) (2026-09-27)


### Bug Fixes

* **migrate:** accept released v0.80.3/v0.80.4 APP ACL predecessors ([892599b](https://github.com/xiangnan0811/houfeng/commit/892599b36c8bfb14e2384894a604e14205f8ac41))
* **migrate:** accept released v0.80.3/v0.80.4 APP ACL predecessors ([effb128](https://github.com/xiangnan0811/houfeng/commit/effb128d10bfe2a904fa39f913528c23ddfc42e0))

## [1.0.0](https://github.com/xiangnan0811/houfeng/compare/v0.80.4...v1.0.0) (2026-09-27)


### ⚠ BREAKING CHANGES

* **lifecycle:** The data model and Agent protocol require a fresh deployment and matching Center/Agent versions. Existing business data that would need conversion is rejected; obsolete lifecycle and standalone monitoring archive/restore/cleanup interfaces are removed without compatibility aliases.

### Features

* **lifecycle:** separate VPS ownership and monitoring control ([cd64c5d](https://github.com/xiangnan0811/houfeng/commit/cd64c5d9df0d81dfa77df2c14446825e863a71ac))

## [0.80.4](https://github.com/xiangnan0811/houfeng/compare/v0.80.3...v0.80.4) (2026-09-25)


### Bug Fixes

* **migrate:** support released P63 database upgrades ([245f450](https://github.com/xiangnan0811/houfeng/commit/245f4500f54e9b32b2c84cb7010f25dc69b14cbb))
* **migrate:** support released P63 database upgrades ([73fb2fb](https://github.com/xiangnan0811/houfeng/commit/73fb2fb198ea2fc35bcebb901ed689531ca27a3c))

## [0.80.3](https://github.com/xiangnan0811/houfeng/compare/v0.80.2...v0.80.3) (2026-09-25)


### Bug Fixes

* **vps:** repair VPS state lifecycle, shared impact confirmation, and archive flows ([4c5823d](https://github.com/xiangnan0811/houfeng/commit/4c5823d5c458140db62b2dc10f3fcb1f8971191f))
* **vps:** repair VPS state lifecycle, shared impact confirmation, and… ([d38c34c](https://github.com/xiangnan0811/houfeng/commit/d38c34cb67abe99635f41d83e7fa348d3ea16262))

## [0.80.2](https://github.com/xiangnan0811/houfeng/compare/v0.80.1...v0.80.2) (2026-09-23)


### Documentation

* consolidate domain contracts and add documentation verification ([5d29c19](https://github.com/xiangnan0811/houfeng/commit/5d29c194eda417b118dabdcdfd5cf0a472061b16))
* 整合领域合同与文档入口，新增文档验证门禁 ([058ccd2](https://github.com/xiangnan0811/houfeng/commit/058ccd28acfc00d668e917c65e9a9ba4fc4d142d))

## [0.80.1](https://github.com/xiangnan0811/houfeng/compare/v0.80.0...v0.80.1) (2026-09-23)


### Documentation

* clarify shared test fixtures and preview troubleshooting ([6cb0263](https://github.com/xiangnan0811/houfeng/commit/6cb0263c4da62c71227e304eef8c720168f225a1))
* clarify shared test fixtures and preview troubleshooting ([dc29912](https://github.com/xiangnan0811/houfeng/commit/dc2991218f0d9923952d9e4e1920f9e5ddb814f6))

## [0.80.0](https://github.com/xiangnan0811/houfeng/compare/v0.79.6...v0.80.0) (2026-09-22)


### Features

* rebuild monitoring instance detail observations ([930f17c](https://github.com/xiangnan0811/houfeng/commit/930f17cd15db5879c060fcdbe36e96aed6d29d74))
* refine monitoring workbench and runtime summaries ([17f2dcd](https://github.com/xiangnan0811/houfeng/commit/17f2dcd447990959a0e204efd854415d256de1e3))
* **web:** align events and command-audit with the observation language ([6c36bad](https://github.com/xiangnan0811/houfeng/commit/6c36bad45fe7b43d4008c81aed41d9637bc55c98))
* **web:** close leftover observation surfaces onto shared notices ([5c451b9](https://github.com/xiangnan0811/houfeng/commit/5c451b9db8b180adffa597ebff23fd3563a27580))
* **web:** complete operator observation workspaces and local acceptance ([3058a99](https://github.com/xiangnan0811/houfeng/commit/3058a998fd961d9d102b91d4d1aa81ce28cdd017))
* **web:** implement approved VPS facts and resource dialogs ([da6c97d](https://github.com/xiangnan0811/houfeng/commit/da6c97d3d6ea63ad285e8fcdb864a6bb64646255))
* **web:** keep list and VPS provenance across shell and records ([7ed8f32](https://github.com/xiangnan0811/houfeng/commit/7ed8f32c944717eae02d511437ed84b2b7574b24))
* **web:** rebuild archive review and restore workspace ([9886b76](https://github.com/xiangnan0811/houfeng/commit/9886b76b5f7c3b0e2653c77ac8aff43b791a2583))
* **web:** rebuild associated operator workspaces ([9ea86eb](https://github.com/xiangnan0811/houfeng/commit/9ea86eb7b0420e0130278c93df21bc5eaab326cf))
* **web:** rebuild monitoring compare as compact dual-column tiles ([6fceb51](https://github.com/xiangnan0811/houfeng/commit/6fceb51994321254947a6ec8a395365f670e05b7))
* **web:** rebuild target list and detail in the observation language ([3514477](https://github.com/xiangnan0811/houfeng/commit/3514477c9de03929e7b98ae2f1daa8f614736ef0))
* **web:** refine subscription insights and operator workflows ([ed3ac82](https://github.com/xiangnan0811/houfeng/commit/ed3ac8290f5a121167b3795b7aec4cb2de0a3363))
* **web:** restyle monitoring drawers in the observation language ([3727827](https://github.com/xiangnan0811/houfeng/commit/372782775df5834947cd7b5a6f913cccb1b6a85d))


### Bug Fixes

* close preview write leaks, stamp runtime-stream receipts, drop dead CSS ([e8d531c](https://github.com/xiangnan0811/houfeng/commit/e8d531c4b8c7fdeb7c2412081baddeca6d8562f5))
* close VPS monitoring handoff and evidence gaps ([40b9317](https://github.com/xiangnan0811/houfeng/commit/40b931794c44dae87179dd3cc4a9bd88d4ff5102))
* finalize operator UI and local acceptance contracts ([0c04c58](https://github.com/xiangnan0811/houfeng/commit/0c04c5891d55f53c6e90f1626c66479aa365186d))
* **web:** align monitoring plot origins and pull notes out of the floor ([8d31cca](https://github.com/xiangnan0811/houfeng/commit/8d31cca4e9e3fa0402f2b3f0ff92740f3375db6a))
* **web:** align monitoring tiles and keep threshold copy off the cap ([5d537bc](https://github.com/xiangnan0811/houfeng/commit/5d537bcfcde43b122cfddfff314c81066b438422))
* **web:** allow keyboard-complete filter option rows ([636c7e8](https://github.com/xiangnan0811/houfeng/commit/636c7e81daad773aff7851102f5f0a1e8253c1e6))
* **web:** close operator UI review mediums for nav, filters, and batch commands ([85aa43d](https://github.com/xiangnan0811/houfeng/commit/85aa43d9fcba1635e73ff03ebde1f46fff095de9))
* **web:** close third-round operator UI review follow-ups ([6d5189d](https://github.com/xiangnan0811/houfeng/commit/6d5189da2e198be62707a78b3e4fe6dca76e8be6))
* **web:** equalize monitoring chart tiles and raise plot height ([ff57252](https://github.com/xiangnan0811/houfeng/commit/ff57252af5283e2c8f749c58a7e5b73105908619))
* **web:** keep binding disposition disabled until metadata arrives ([357fc40](https://github.com/xiangnan0811/houfeng/commit/357fc40f76c533b01d2d2b242a80be4d3c5c49ab))
* **web:** keep monitoring list attention silent on 正常 ([620d205](https://github.com/xiangnan0811/houfeng/commit/620d20517eb0e54af2b674f7b71374c8524bcc65))
* **web:** keep subscription trend pan-y in CSS ([42ed31e](https://github.com/xiangnan0811/houfeng/commit/42ed31eafc7741c13f39842a8ca78ed5ce3e5198))
* **web:** lift monitoring detail tiles off the nested well ([e274632](https://github.com/xiangnan0811/houfeng/commit/e27463228ba1b4b291bb4c3f88187f752337eade))
* **web:** load list batch command styles and close remaining review items ([69f02d8](https://github.com/xiangnan0811/houfeng/commit/69f02d8b24a0eae77386a6eec884188ca1e64bb6))
* **web:** make monitoring-detail abnormal states a first-class notice ([1d36bde](https://github.com/xiangnan0811/houfeng/commit/1d36bde6a3c38de6d74063bf4a79c45ced106a65))
* **web:** move runtime freshness into the header and drop health copy ([e29ef8a](https://github.com/xiangnan0811/houfeng/commit/e29ef8aba5d2eb08511377bfd97e2250372fecb1))
* **web:** preserve shared VPS form control density ([45c1fb5](https://github.com/xiangnan0811/houfeng/commit/45c1fb55cb8102cdb3d5c5c175cb3becc2d34f48))
* **web:** stack notice wells on narrow screens and drop unused EventList ([53f97c0](https://github.com/xiangnan0811/houfeng/commit/53f97c04a2670d590479a661f59785263f869a12))
* **web:** tighten chart gutters and restore hover tooltips ([e8e372d](https://github.com/xiangnan0811/houfeng/commit/e8e372d815d6b54e8b91622e8cfe4b267186a276))


### Documentation

* **spec:** record monitoring detail runtime and navigation facts ([3fd9e50](https://github.com/xiangnan0811/houfeng/commit/3fd9e508aaa7affbf1c9ea95502cd3a95c5f69a2))
* **workspace:** record operator UI local acceptance ([a7e4a90](https://github.com/xiangnan0811/houfeng/commit/a7e4a901a1c847edc31b2dfac7006ce38ea2c682))

## [0.79.6](https://github.com/xiangnan0811/houfeng/compare/v0.79.5...v0.79.6) (2026-09-01)


### Bug Fixes

* **center:** support exact ACL successor upgrades ([06a6f0c](https://github.com/xiangnan0811/houfeng/commit/06a6f0c3906e067bde25abd5c345190a3851b047))

## [0.79.5](https://github.com/xiangnan0811/houfeng/compare/v0.79.4...v0.79.5) (2026-08-31)


### Bug Fixes

* **monitoring:** stabilize heartbeat incident notifications ([4b093c7](https://github.com/xiangnan0811/houfeng/commit/4b093c7812e30d67edae61908c3991ce33416dab))

## [0.79.4](https://github.com/xiangnan0811/houfeng/compare/v0.79.3...v0.79.4) (2026-08-30)


### Bug Fixes

* **agent:** bound backlog replay without starving fresh sync ([3e0f4b0](https://github.com/xiangnan0811/houfeng/commit/3e0f4b0166d940a77a5d3abcd78e3b271f016043))
* **center:** make replay projections monotonic and idempotent ([629039c](https://github.com/xiangnan0811/houfeng/commit/629039c8553eb61fa8cb783d596906d33ad2f0cd))
* **center:** run activity projection under immutable-fact ACL ([3777c1a](https://github.com/xiangnan0811/houfeng/commit/3777c1a09add3cbe76cf7428e9cf747b1c7251ab))
* keep agent replay fresh and projections monotonic ([fd9e7a5](https://github.com/xiangnan0811/houfeng/commit/fd9e7a5e95f156be5bd0dfcdb65ad62d2099e031))


### Documentation

* **trellis:** record replay and projection contracts ([93893ce](https://github.com/xiangnan0811/houfeng/commit/93893cea2704b0664aca9aade4cab52cba5d8fac))

## [0.79.3](https://github.com/xiangnan0811/houfeng/compare/v0.79.2...v0.79.3) (2026-08-30)


### Bug Fixes

* **center:** preserve insert-only agent sync idempotency ([a322c99](https://github.com/xiangnan0811/houfeng/commit/a322c990fbf203ff53fcb2a607a96f7f6af9b72b))
* **center:** preserve insert-only agent sync idempotency ([d9c4560](https://github.com/xiangnan0811/houfeng/commit/d9c4560c680ff7827f159941b7a362cca84826ed))


### Documentation

* **trellis:** record agent sync ACL fix evidence ([e2ec54a](https://github.com/xiangnan0811/houfeng/commit/e2ec54a116b6a60c698319c6b4baa703e7a4abc4))

## [0.79.2](https://github.com/xiangnan0811/houfeng/compare/v0.79.1...v0.79.2) (2026-08-30)


### Bug Fixes

* **agent:** unblock heartbeat queue after authority changes ([ae46b45](https://github.com/xiangnan0811/houfeng/commit/ae46b454424bf6002240a130d796383f6b70f7d9))
* **agent:** unblock heartbeat queue after authority changes ([533f623](https://github.com/xiangnan0811/houfeng/commit/533f623899dea93587de29fb1cd4fff9f4aecf8d))


### Documentation

* **trellis:** plan monitoring agent heartbeat ingestion ([61fe8ff](https://github.com/xiangnan0811/houfeng/commit/61fe8ff3cb4706fd975dd5db2d322360b40cc158))

## [0.79.1](https://github.com/xiangnan0811/houfeng/compare/v0.79.0...v0.79.1) (2026-08-29)


### Bug Fixes

* restore monitoring agent bootstrap ([5471937](https://github.com/xiangnan0811/houfeng/commit/54719379541f5168a1493ee9d7d44e8c03964276))
* restore monitoring agent bootstrap ([30cbe86](https://github.com/xiangnan0811/houfeng/commit/30cbe86597469eb29e39d7989dcd52d3c03c3434))


### Documentation

* **trellis:** plan monitoring agent bootstrap ([4ded7af](https://github.com/xiangnan0811/houfeng/commit/4ded7af97a0aeaa460da5935865042c3f71c4e84))

## [0.79.0](https://github.com/xiangnan0811/houfeng/compare/v0.78.0...v0.79.0) (2026-08-29)


### Features

* support existing NPM proxy modes ([123f856](https://github.com/xiangnan0811/houfeng/commit/123f85656b2e520b048c6486cbafd028a0c57e21))
* support existing NPM proxy modes ([1fa3eb3](https://github.com/xiangnan0811/houfeng/commit/1fa3eb33af309f9b503f0a18c5e27d8d0459817a))


### Documentation

* **trellis:** plan NPM proxy compatibility ([d61d4d3](https://github.com/xiangnan0811/houfeng/commit/d61d4d37b6c4f237f3ad4dc6ff2771c8d9da47b1))

## [0.78.0](https://github.com/xiangnan0811/houfeng/compare/v0.77.6...v0.78.0) (2026-08-28)


### Features

* harden VPS write idempotency ([080d2c0](https://github.com/xiangnan0811/houfeng/commit/080d2c025bf843d193f9d5fb69542af18083918e))

## [0.77.6](https://github.com/xiangnan0811/houfeng/compare/v0.77.5...v0.77.6) (2026-08-28)


### Bug Fixes

* harden VPS detail ownership and subscription contracts ([#466](https://github.com/xiangnan0811/houfeng/issues/466)) ([e3ee6aa](https://github.com/xiangnan0811/houfeng/commit/e3ee6aa2333b9d34f72d6267eb106e5a8208501d))

## [0.77.5](https://github.com/xiangnan0811/houfeng/compare/v0.77.4...v0.77.5) (2026-08-27)


### Bug Fixes

* close remaining v0.77.5 hardening seams ([186ced0](https://github.com/xiangnan0811/houfeng/commit/186ced0aa413d13f1d7300323cdb7f0b6340df69))
* close remaining v0.77.5 hardening seams ([#464](https://github.com/xiangnan0811/houfeng/issues/464)) ([186ced0](https://github.com/xiangnan0811/houfeng/commit/186ced0aa413d13f1d7300323cdb7f0b6340df69))
* **vps:** keep disabled IP quality off Overview judgement ([96520df](https://github.com/xiangnan0811/houfeng/commit/96520df48fd8fc3bd6d002f727a85fd6f5b0ea54))
* **web:** own remaining Legacy writes after route switch ([0cdbea8](https://github.com/xiangnan0811/houfeng/commit/0cdbea88b0190818b97007652546f77b4e78e97f))


### Documentation

* record v0.77.5 closeout contracts ([b5bdcf3](https://github.com/xiangnan0811/houfeng/commit/b5bdcf3a46654d8d8626cb9f157919b8f126bf0f))

## [0.77.4](https://github.com/xiangnan0811/houfeng/compare/v0.77.3...v0.77.4) (2026-08-27)


### Bug Fixes

* harden v0.77.4 subscription and VPS recovery ([a1f3124](https://github.com/xiangnan0811/houfeng/commit/a1f3124c869ea82cc6bc1b5688f90fc62f040d36))
* **subscriptions:** harden idempotent create contracts ([f3946ca](https://github.com/xiangnan0811/houfeng/commit/f3946ca07c098a16b3e67552de259d0a5134d461))
* **vps:** harden mutation conflict recovery ([b9a0cc8](https://github.com/xiangnan0811/houfeng/commit/b9a0cc88bd4d798df419790a87419e34138a062e))
* **vps:** keep disabled IP quality non-judging ([ef05a34](https://github.com/xiangnan0811/houfeng/commit/ef05a34ce79f76181db48d051026821a2655a7f0))


### Documentation

* **spec:** record v0.77.4 hardening contracts ([c6c2f7d](https://github.com/xiangnan0811/houfeng/commit/c6c2f7d3fe6f8a4feeb7cd9ec90939fe15eb3f4b))

## [0.77.3](https://github.com/xiangnan0811/houfeng/compare/v0.77.2...v0.77.3) (2026-08-26)


### Documentation

* archive VPS overview hardening task ([f540943](https://github.com/xiangnan0811/houfeng/commit/f5409439eb7c61a9b1f41b1c703ba91e4674a136))
* **task:** complete VPS hardening closeout ([b28ba6f](https://github.com/xiangnan0811/houfeng/commit/b28ba6f5053fbdc06f84773fe1f816fef2776690))
* **task:** record VPS hardening release ([0c4962d](https://github.com/xiangnan0811/houfeng/commit/0c4962dc2ddeb395f2b8b81b3080abfb04b08434))

## [0.77.2](https://github.com/xiangnan0811/houfeng/compare/v0.77.1...v0.77.2) (2026-08-26)


### Bug Fixes

* harden VPS overview after v0.77.1 ([0a54b50](https://github.com/xiangnan0811/houfeng/commit/0a54b50af36284b8ccc94fbc97b232b8f23ad5e0))
* **overview:** harden backend judgment contracts ([2dda743](https://github.com/xiangnan0811/houfeng/commit/2dda74372619083438d248762e19e4aaf0721046))
* **subscriptions:** make VPS creates idempotent ([e62e485](https://github.com/xiangnan0811/houfeng/commit/e62e485a442201e04f481e2311936399d4b7ca9f))
* **web:** harden VPS overview management flows ([1043e08](https://github.com/xiangnan0811/houfeng/commit/1043e08c89880b39f2e2011fe680774cbbc25ead))


### Documentation

* **task:** record VPS overview hardening delivery ([d153b8e](https://github.com/xiangnan0811/houfeng/commit/d153b8e2776ac845325cbfe8a0cff6ed9220ecd0))
* **task:** record VPS overview hardening PR ([6212f66](https://github.com/xiangnan0811/houfeng/commit/6212f66f42a19bb6af2e39f3e0fa84ec8aee032b))

## [0.77.1](https://github.com/xiangnan0811/houfeng/compare/v0.77.0...v0.77.1) (2026-08-26)


### Documentation

* **task:** close VPS overview launch delivery ([3b7fb35](https://github.com/xiangnan0811/houfeng/commit/3b7fb356184430b3d30ee2a5fe79aa01c90b475d))

## [0.77.0](https://github.com/xiangnan0811/houfeng/compare/v0.76.1...v0.77.0) (2026-08-26)


### Features

* harden VPS overview lifecycle launch ([0f81e8b](https://github.com/xiangnan0811/houfeng/commit/0f81e8bf391b43925cd217790b8e7defba9e402d))
* **lifecycle:** harden VPS cancellation consistency ([926ff27](https://github.com/xiangnan0811/houfeng/commit/926ff2760cdf372bdf64ede9c2a0a1ac2eafe7b3))
* **vps-overview:** enrich anomaly action contracts ([6048692](https://github.com/xiangnan0811/houfeng/commit/604869244810022ea2efef0c88f920e77365aa3c))
* **web:** harden overview destinations ([3ee214a](https://github.com/xiangnan0811/houfeng/commit/3ee214a7381281e43328a57ea48c617370ae4b04))
* **web:** harden VPS lifecycle workflows ([5718ff6](https://github.com/xiangnan0811/houfeng/commit/5718ff6c7806321927bfe77a966682e5f3b0c14c))


### Bug Fixes

* **lifecycle:** stabilize terminal and shared-row transitions ([87fea04](https://github.com/xiangnan0811/houfeng/commit/87fea043e9d21b750798f1b696284a58314b70e9))


### Documentation

* **task:** record premerge verification ([7da35e0](https://github.com/xiangnan0811/houfeng/commit/7da35e0322725e09e937be70313f0c4201a53e13))
* **task:** record VPS overview launch P1 ([4f3e808](https://github.com/xiangnan0811/houfeng/commit/4f3e8083854cb7c7c1fa86f051272b14c5c5de33))
* **task:** refresh launch verification evidence ([2826402](https://github.com/xiangnan0811/houfeng/commit/2826402772f82a10fcf7a70d3192212b8589a51f))

## [0.76.1](https://github.com/xiangnan0811/houfeng/compare/v0.76.0...v0.76.1) (2026-08-24)


### Bug Fixes

* **release:** publish stable Compose env asset ([#450](https://github.com/xiangnan0811/houfeng/issues/450)) ([26d602a](https://github.com/xiangnan0811/houfeng/commit/26d602a3a4ea58340f3a04e801027bcadd4d0987))

## [0.76.0](https://github.com/xiangnan0811/houfeng/compare/v0.75.1...v0.76.0) (2026-08-24)


### Features

* **deploy:** ship production Compose deployment ([#448](https://github.com/xiangnan0811/houfeng/issues/448)) ([d2c2ba3](https://github.com/xiangnan0811/houfeng/commit/d2c2ba3fad90992b46bfe7e71869b2da262ca07c))

## [0.75.1](https://github.com/xiangnan0811/houfeng/compare/v0.75.0...v0.75.1) (2026-08-24)


### Bug Fixes

* **vps:** complete detail overview remediation ([#444](https://github.com/xiangnan0811/houfeng/issues/444)) ([80abdd3](https://github.com/xiangnan0811/houfeng/commit/80abdd3e6e9d81033c097bb24bc7ac1eb428c815))

## [0.75.0](https://github.com/xiangnan0811/houfeng/compare/v0.74.0...v0.75.0) (2026-08-23)


### Features

* **vps:** close overview management action gap ([#438](https://github.com/xiangnan0811/houfeng/issues/438)) ([af23844](https://github.com/xiangnan0811/houfeng/commit/af23844adc82ce97e6815a3dbd8706f7fdab10e8))

## [0.74.0](https://github.com/xiangnan0811/houfeng/compare/v0.73.1...v0.74.0) (2026-08-22)


### Features

* **records:** assemble readiness, backup, and restore gates ([#433](https://github.com/xiangnan0811/houfeng/issues/433)) ([79f62aa](https://github.com/xiangnan0811/houfeng/commit/79f62aac20dadd945d0159a1ca2d79076054c68a))


### Bug Fixes

* **records:** make portability blob keys musl- and S3-safe ([#436](https://github.com/xiangnan0811/houfeng/issues/436)) ([38a5524](https://github.com/xiangnan0811/houfeng/commit/38a5524dfb218199892728647760f88c5c15d234))

## [0.73.1](https://github.com/xiangnan0811/houfeng/compare/v0.73.0...v0.73.1) (2026-08-21)


### Bug Fixes

* **records:** keep archive restore aligned with S3 put and wrappers ([#431](https://github.com/xiangnan0811/houfeng/issues/431)) ([3418e0c](https://github.com/xiangnan0811/houfeng/commit/3418e0ca10661f0d5710a98b1c0ddad8022d7535))

## [0.73.0](https://github.com/xiangnan0811/houfeng/compare/v0.72.0...v0.73.0) (2026-08-21)


### Features

* **records:** restore archive evidence, attachments, and isolated PDF ([#428](https://github.com/xiangnan0811/houfeng/issues/428)) ([c708151](https://github.com/xiangnan0811/houfeng/commit/c708151981eda451cf0f064e708fb71dea4c24e2))

## [0.72.0](https://github.com/xiangnan0811/houfeng/compare/v0.71.0...v0.72.0) (2026-08-21)


### Features

* **records:** add official record export, import, and archive portability ([#425](https://github.com/xiangnan0811/houfeng/issues/425)) ([9e910d7](https://github.com/xiangnan0811/houfeng/commit/9e910d7c4c2b743e930de051e9590f6e5171d744))

## [0.71.0](https://github.com/xiangnan0811/houfeng/compare/v0.70.0...v0.71.0) (2026-08-21)


### Features

* **records:** add the records comparison workbench ([#423](https://github.com/xiangnan0811/houfeng/issues/423)) ([aacb9c5](https://github.com/xiangnan0811/houfeng/commit/aacb9c5096cb484fdfddb3ce78056fc834ed3569))

## [0.70.0](https://github.com/xiangnan0811/houfeng/compare/v0.69.0...v0.70.0) (2026-08-20)


### Features

* **activity:** VPS records activity overview and subject timelines ([#422](https://github.com/xiangnan0811/houfeng/issues/422)) ([b3901e5](https://github.com/xiangnan0811/houfeng/commit/b3901e5f1617fb0d9eb91999687f7a91f382b85a))


### Documentation

* **task:** rebaseline the activity overview plan against current main ([31bdeea](https://github.com/xiangnan0811/houfeng/commit/31bdeea9ba2de9154693dabc2c7256457a873c61))


### CI

* stop a broken apt mirror from consuming the browser gate ([d44c29f](https://github.com/xiangnan0811/houfeng/commit/d44c29f816409d7c812fd506565c896c75adceb6))
* 限制 Chromium 依赖安装的失败半径 ([d127933](https://github.com/xiangnan0811/houfeng/commit/d127933f988e9d239f92f68025c545688d31be6a))

## [0.69.0](https://github.com/xiangnan0811/houfeng/compare/v0.68.0...v0.69.0) (2026-08-19)


### Features

* **recordsearch:** add search index migration and APP ACL fragment ([61b6b91](https://github.com/xiangnan0811/houfeng/commit/61b6b913b554139b5b7e32e9415f2514b66b2e92))
* **recordsearch:** add search query normalization and bound page cursor ([15a6c12](https://github.com/xiangnan0811/houfeng/commit/15a6c121c0e374de055d033f498d49d39daa89b4))
* **recordsearch:** backfill the index with a shadow-generation rebuild ([403148d](https://github.com/xiangnan0811/houfeng/commit/403148da53ea5d9e2f52300a964fceaa39eb02ab))
* **recordsearch:** derive indexed document text from the render model ([7a786e9](https://github.com/xiangnan0811/houfeng/commit/7a786e98ebd4b8b9da633bc222d2b22955d50cbf))
* **recordsearch:** project committed records into the search index ([fe4a296](https://github.com/xiangnan0811/houfeng/commit/fe4a29646f3dc0e4e0bda86c141a8dc3683cd9d9))
* **recordsearch:** publish an initial search generation at startup ([83141b3](https://github.com/xiangnan0811/houfeng/commit/83141b3c7563d73328f1d9a22cfd607a778bf422))
* **recordsearch:** purge indexed copies when a record is deleted ([0793494](https://github.com/xiangnan0811/houfeng/commit/0793494340710a44ec43f05e92679702d2fde89f))
* **recordsearch:** serve authorized pages from the search index ([0619a83](https://github.com/xiangnan0811/houfeng/commit/0619a83dc8ba7b4ea995c32f0f6f75dee75238d1))
* **records:** page the draft list with a keyset cursor ([e387bc1](https://github.com/xiangnan0811/houfeng/commit/e387bc17bcd723442d0e8ca66e9926fa4cf0844b))
* **records:** serve search from the index and retire the in-memory filter ([147455d](https://github.com/xiangnan0811/houfeng/commit/147455db5936d36c8ce0412568fa739aba9c02be))
* **web:** add the records search and drafts pages ([422230c](https://github.com/xiangnan0811/houfeng/commit/422230c2fb51cb1142e087bbc6f9682832551863))
* **web:** add the records search client and URL filter codec ([fc6d009](https://github.com/xiangnan0811/houfeng/commit/fc6d0091e8e37951dff8d71896be21cf3e59777d))
* **web:** find records from the global search palette ([683e817](https://github.com/xiangnan0811/houfeng/commit/683e817e2cbadb363dd2b93af46f395554edbdab))
* **web:** lead from the palette to the full records result set ([a34469d](https://github.com/xiangnan0811/houfeng/commit/a34469d7d3e822344e0b4e1eb060d9d42fd8df66))


### Documentation

* **recordsearch:** record the projection and layering decisions ([a302d4d](https://github.com/xiangnan0811/houfeng/commit/a302d4d556978b326c2266edccc2572e1dd13136))
* **spec:** record the search index and palette boundary contracts ([c01663d](https://github.com/xiangnan0811/houfeng/commit/c01663df684665d94b1378a63c01592afe91637c))
* **trellis:** reconcile records search plan with current main ([6492c8a](https://github.com/xiangnan0811/houfeng/commit/6492c8a44f698ab3837a345937d79d260a64c139))

## [0.68.0](https://github.com/xiangnan0811/houfeng/compare/v0.67.0...v0.68.0) (2026-08-18)


### Features

* **records:** add houfeng markdown document dialect ([796d631](https://github.com/xiangnan0811/houfeng/commit/796d63110f32be681075ea3e95f784358ba817b1))
* **records:** Markdown 编辑、阅读、差异与材料工作区 ([d41c863](https://github.com/xiangnan0811/houfeng/commit/d41c8630b7d3d9e2b18a97caf6ca2618a0765f30))
* **web:** add record markdown workspace ([eed7d97](https://github.com/xiangnan0811/houfeng/commit/eed7d975e86b7a7e65bd2c9d0575ba79a10cfbcf))


### Documentation

* **trellis:** record markdown workspace decisions ([199d2a2](https://github.com/xiangnan0811/houfeng/commit/199d2a2b71ac14b18177aa3f11f55cc1a29404a2))

## [0.67.0](https://github.com/xiangnan0811/houfeng/compare/v0.66.0...v0.67.0) (2026-08-17)


### Features

* **records:** add bounded action list seam ([ec2c351](https://github.com/xiangnan0811/houfeng/commit/ec2c351a5fc9e5dd8c44eff1ab622a5fc3fc8f03))
* **records:** add collaboration and notification platform ([a313786](https://github.com/xiangnan0811/houfeng/commit/a3137864e475bec27efb7c173099a2d2a9c57701))
* **records:** add collaboration deletion adapter ([b1e4c0b](https://github.com/xiangnan0811/houfeng/commit/b1e4c0b13d0fa9b98ea9c373b5789f9e0e040b79))
* **records:** add collaboration revision participant ([e73f628](https://github.com/xiangnan0811/houfeng/commit/e73f628c647f5e5d60b8c473bd876b087532a0af))
* **records:** add collaboration schema foundation ([8ec7d31](https://github.com/xiangnan0811/houfeng/commit/8ec7d31c5df277320941d143d7dd2e5d5776b5e3))
* **records:** add controlled collaboration surfaces ([5bfd4df](https://github.com/xiangnan0811/houfeng/commit/5bfd4dfe98ade9227715604ac3a31f2d7935f312))
* **records:** add idempotent record actions ([594f7af](https://github.com/xiangnan0811/houfeng/commit/594f7af1149df0e5c6ddbd0fc0b627ee007e04fe))
* **records:** add notification recipient facts ([8c94ee4](https://github.com/xiangnan0811/houfeng/commit/8c94ee49ef2c9220d9f43943f33658f486161580))
* **records:** add scoped external notification delivery ([d9040aa](https://github.com/xiangnan0811/houfeng/commit/d9040aa37a17ab9ed468c10302ca220e3b52a3d6))
* **records:** add watch preferences ([2173bbb](https://github.com/xiangnan0811/houfeng/commit/2173bbbe539103ce005a33c1b803846108c28489))
* **records:** define safe comment markdown contract ([f00cbe3](https://github.com/xiangnan0811/houfeng/commit/f00cbe306aaa0f5317d74878417bd88dbca47795))
* **records:** expose protected comment endpoints ([06bc2a4](https://github.com/xiangnan0811/houfeng/commit/06bc2a46eb1ff37ae2f0aa264d9bdad5e1b5fcac))
* **records:** persist collaborative comment lifecycle ([0603034](https://github.com/xiangnan0811/houfeng/commit/06030346558af03d663356b53425aa9e698c5608))
* **records:** project collaboration inbox ([f95a3d9](https://github.com/xiangnan0811/houfeng/commit/f95a3d96a9262c4ccc355a45c44891463750323f))
* **records:** publish collaboration providers ([b9fe57c](https://github.com/xiangnan0811/houfeng/commit/b9fe57ce6ab84d61cca915c9c35e6020db194bb8))


### Bug Fixes

* **recordplatform:** bind outbox events to subjects ([10500a9](https://github.com/xiangnan0811/houfeng/commit/10500a945ba74ecd443fb356666762162b07b8e5))
* **records:** align comment validation classifications ([96ff5f8](https://github.com/xiangnan0811/houfeng/commit/96ff5f8db053f7e8c2d6937f829dda37d64accb5))
* **records:** anchor initial watch preference ([20f8a72](https://github.com/xiangnan0811/houfeng/commit/20f8a7255f620c0ca0667edaa3d8b863bf689c6b))
* **records:** batch activity provenance validation ([4467e14](https://github.com/xiangnan0811/houfeng/commit/4467e144fbbe5441134722c4bdd5ad112bbb18b0))
* **records:** bind notifications to source epochs ([05e7945](https://github.com/xiangnan0811/houfeng/commit/05e7945e3ecee909f6314a6c0fe223a41d6b8ea7))
* **records:** bound action versions to bigint ([7cb8807](https://github.com/xiangnan0811/houfeng/commit/7cb88077161b29441bee9c9444834ce7b37040bf))
* **records:** bound collaboration provider publications ([1365250](https://github.com/xiangnan0811/houfeng/commit/13652502b8082a9c3dd07ac212272fc4af4bd673))
* **records:** bound portable audit counters ([09c91c8](https://github.com/xiangnan0811/houfeng/commit/09c91c86240cdc15a30f7e19d0156be0e6034433))
* **records:** close collaboration read fences ([ac9ac39](https://github.com/xiangnan0811/houfeng/commit/ac9ac39a03f05b34f010d3ebe4210418dc300c04))
* **records:** close collaboration redaction bypasses ([c8bd3da](https://github.com/xiangnan0811/houfeng/commit/c8bd3da55363fd9bb1a8176220927776de462c05))
* **records:** close comment collaboration refresh gaps ([dcaf031](https://github.com/xiangnan0811/houfeng/commit/dcaf0314a796d97ab371571b14b86edce5df65f9))
* **records:** close comment markdown parser gaps ([3c07cd7](https://github.com/xiangnan0811/houfeng/commit/3c07cd71835ec4c1616a68a98e46a61c72d38a60))
* **records:** close external provider responses ([7cbe507](https://github.com/xiangnan0811/houfeng/commit/7cbe50756ecd7ed43f39bbd0120b5652dc7e99c8))
* **records:** constrain collaboration deletion privileges ([ec6c5b6](https://github.com/xiangnan0811/houfeng/commit/ec6c5b64aa73c9c084d9712b9fde0e601c588186))
* **records:** fence external delivery planning ([0dec449](https://github.com/xiangnan0811/houfeng/commit/0dec44997c0ef731ad4f6acf79e401c2268c3cae))
* **records:** harden collaboration persistence bounds ([15a7b9b](https://github.com/xiangnan0811/houfeng/commit/15a7b9bb924af761841d999cbfd039a3d3baa361))
* **records:** harden collaboration provider contracts ([1587b8a](https://github.com/xiangnan0811/houfeng/commit/1587b8ae4626b0b4dee4008732159e4bd822263c))
* **records:** harden collaboration web surfaces ([c1231b3](https://github.com/xiangnan0811/houfeng/commit/c1231b3bd5937e97d0be7c30c582737e98902fcf))
* **records:** isolate inbox target failures ([ee5b880](https://github.com/xiangnan0811/houfeng/commit/ee5b880d4da0f36d170b0050f8ac989084fb3f39))
* **records:** normalize malformed comment replies ([fb904fd](https://github.com/xiangnan0811/houfeng/commit/fb904fd1976f0fd133f798ed02c34b88fa94bd19))
* **records:** preserve authorized action details ([28c24c0](https://github.com/xiangnan0811/houfeng/commit/28c24c07e0c886f5e9ecf8b32c8344038e268296))
* **records:** preserve collaboration replay bounds ([9c1c649](https://github.com/xiangnan0811/houfeng/commit/9c1c649624f339d188347be9d09716be548d9237))
* **records:** preserve exact comment render shapes ([a27b2fa](https://github.com/xiangnan0811/houfeng/commit/a27b2fa24d86ce13d9687e3f94d1b9adf1ada8f3))
* **records:** preserve portable notification audits ([5d4aff1](https://github.com/xiangnan0811/houfeng/commit/5d4aff147be09955d86e1582b2780e4f013ea166))
* **records:** refresh action authorization ([1102940](https://github.com/xiangnan0811/houfeng/commit/1102940cdfb4394f050d855cf491faf81d89921b))
* **records:** refresh watch authorization ([74da8e6](https://github.com/xiangnan0811/houfeng/commit/74da8e60f9cb50c8dd792ec10f58adc42a6087d3))
* **records:** reject ambiguous collaboration queries ([28f73e4](https://github.com/xiangnan0811/houfeng/commit/28f73e407848e7a57f4ba1706e1e0f27f849e13a))
* **records:** reject invalid comment request encoding ([052ef5e](https://github.com/xiangnan0811/houfeng/commit/052ef5e55d672d26488ac423ac3d56e872dae31c))
* **records:** revalidate inbox recipients ([f2072a7](https://github.com/xiangnan0811/houfeng/commit/f2072a7ac5aba1f520a03d9de331c515639f91b0))
* **records:** seal external provider delivery ([71a3c1f](https://github.com/xiangnan0811/houfeng/commit/71a3c1f8dbbe9c2c21e53f786baece5bf6d6afb4))
* **records:** stabilize collaboration revision guarantees ([de172cd](https://github.com/xiangnan0811/houfeng/commit/de172cd6a815154df11aa4e430c56b3826385b1e))
* **records:** supersede stale inbox targets ([d62950f](https://github.com/xiangnan0811/houfeng/commit/d62950f77fd274b3bc5494882baf10ec56190536))
* **records:** surface inbox source outages ([42429f3](https://github.com/xiangnan0811/houfeng/commit/42429f34f51ea66d6fa6a169a9f52a951bcbd461))
* **records:** validate canonical comment link ports ([0011282](https://github.com/xiangnan0811/houfeng/commit/0011282eaae74b85ea20e6ae3c8c6428bd522640))
* **records:** validate portable collaboration history ([ce1698d](https://github.com/xiangnan0811/houfeng/commit/ce1698d184f70b374c703d0ba08e7a22f66c1bc2))
* **web:** decode versioned watch anchors ([0494966](https://github.com/xiangnan0811/houfeng/commit/049496645ed422def83310d1616460fdf7e43995))


### Documentation

* **trellis:** finalize records collaboration handoff ([c6742c3](https://github.com/xiangnan0811/houfeng/commit/c6742c3c27d33a8c065b6471255c9bea2269a5e5))
* **trellis:** rebaseline records collaboration ([f25d750](https://github.com/xiangnan0811/houfeng/commit/f25d750858c0643c54857321ee859363cffe01ad))

## [0.66.0](https://github.com/xiangnan0811/houfeng/compare/v0.65.0...v0.66.0) (2026-08-17)


### Features

* **evidence:** wire production composition boundary ([6a0122a](https://github.com/xiangnan0811/houfeng/commit/6a0122a7fd6aa86145e4e7d6ac70609ab8f59f22))
* **evidence:** wire production composition boundary ([9ac3e25](https://github.com/xiangnan0811/houfeng/commit/9ac3e255bcb62389ee9d6fde1fe3d294d9e59bd9))

## [0.65.0](https://github.com/xiangnan0811/houfeng/compare/v0.64.0...v0.65.0) (2026-08-16)


### Features

* **evidence:** add capture APIs and lifecycle adapters ([530f9b4](https://github.com/xiangnan0811/houfeng/commit/530f9b485c1b7a0aa128e62204c0cb41a68d0265))
* **evidence:** add web capture picker and renderers ([c871866](https://github.com/xiangnan0811/houfeng/commit/c871866b5ebe1ac0daa826dcbf9c05e0ea79c6db))
* **evidence:** enforce capacity and schedule maintenance ([020ae7c](https://github.com/xiangnan0811/houfeng/commit/020ae7cc7cec22306fb9b080de30c8ed1d9cca0e))
* **records:** add evidence capture and lifecycle platform ([e47f3da](https://github.com/xiangnan0811/houfeng/commit/e47f3da3055a761c4d00c14ef03447b7f45ba204))


### Documentation

* **trellis:** record evidence Task 5 contracts ([af56988](https://github.com/xiangnan0811/houfeng/commit/af56988460d78571e16f96579278a32fd9a2a632))
* **trellis:** record evidence Task 6 contracts ([0142cf2](https://github.com/xiangnan0811/houfeng/commit/0142cf22cba63b0fef8dbfe51f3f1848017a0443))
* **trellis:** record evidence Task 7 contracts ([65eefa7](https://github.com/xiangnan0811/houfeng/commit/65eefa71bcf741cca1866f9a114a8433fef54aa0))
* **trellis:** record Task 7 delivery evidence ([38f2096](https://github.com/xiangnan0811/houfeng/commit/38f2096d5159743400e23be12f83589c6a625822))

## [0.64.0](https://github.com/xiangnan0811/houfeng/compare/v0.63.1...v0.64.0) (2026-08-16)


### Features

* **evidence:** add initial authoritative adapters ([c0d27ad](https://github.com/xiangnan0811/houfeng/commit/c0d27ad6830c65eeb169575d4f4debb610614e91))
* **records:** add evidence snapshot foundation ([7229a9c](https://github.com/xiangnan0811/houfeng/commit/7229a9c10226ef5a31cbdd1e240312b3e74d4c3c))
* **records:** add evidence snapshot foundation and authoritative adapters ([1637848](https://github.com/xiangnan0811/houfeng/commit/1637848e78729408cf8d111d998cc5d0c0ff1435))


### Documentation

* **trellis:** record evidence platform progress ([8eda170](https://github.com/xiangnan0811/houfeng/commit/8eda17043a73857dbf35bc628cad028e9b9efa06))

## [0.63.1](https://github.com/xiangnan0811/houfeng/compare/v0.63.0...v0.63.1) (2026-08-09)


### Documentation

* **trellis:** close VPS attachment storage child ([#401](https://github.com/xiangnan0811/houfeng/issues/401)) ([c945b0c](https://github.com/xiangnan0811/houfeng/commit/c945b0c0a4a9879344257a14f3d545c7d6e98448))

## [0.63.0](https://github.com/xiangnan0811/houfeng/compare/v0.62.0...v0.63.0) (2026-08-09)


### Features

* **attachments:** add secure content data plane ([b510b31](https://github.com/xiangnan0811/houfeng/commit/b510b3198395efbdee86dd428b6af2fa3a361919))
* **attachments:** add secure storage and delivery ([#400](https://github.com/xiangnan0811/houfeng/issues/400)) ([78bf44c](https://github.com/xiangnan0811/houfeng/commit/78bf44c16e5dbd93f5a238d1442021702d000f2d))
* **attachments:** add storage foundation ([2b1ecfa](https://github.com/xiangnan0811/houfeng/commit/2b1ecfa360204b120a41d06ac659ac64d205aaa3))
* **attachments:** integrate records lifecycle and delivery ([1887821](https://github.com/xiangnan0811/houfeng/commit/1887821ceed82cc1e01ec829be0c70923cf5203c))


### Documentation

* **trellis:** close VPS records core child ([db8bca6](https://github.com/xiangnan0811/houfeng/commit/db8bca6936ea25b90e588a818839bffcf6ea85ea))

## [0.62.0](https://github.com/xiangnan0811/houfeng/compare/v0.61.0...v0.62.0) (2026-08-04)


### Features

* **records:** add permanent deletion and web transport ([0a99947](https://github.com/xiangnan0811/houfeng/commit/0a9994775d0618a3f728854ae30446b136d4ec46))
* **records:** add records core schema and domain contracts ([c032a1d](https://github.com/xiangnan0811/houfeng/commit/c032a1d5715865f4999954375b5c0a9bc196424b))
* **records:** add records core, drafts, and deletion ([2279a7f](https://github.com/xiangnan0811/houfeng/commit/2279a7fdee837fdab9c714e12b0651367e0a0875))
* **records:** add revision draft and HTTP behavior ([4b0a6b4](https://github.com/xiangnan0811/houfeng/commit/4b0a6b41121a5e391d1bd78a9d7aefac12304229))


### Bug Fixes

* **migrate:** preserve frozen r1 runtime admission ([1ade5e8](https://github.com/xiangnan0811/houfeng/commit/1ade5e8678de548274c013e10979f16d8b73684c))
* **records:** close deletion review findings ([ba5f2d8](https://github.com/xiangnan0811/houfeng/commit/ba5f2d8d21cc09d1a47318b6ecbe1239aa60a331))


### Documentation

* **trellis:** activate VPS records core ([afe21ab](https://github.com/xiangnan0811/houfeng/commit/afe21ab37e92e4a3a9fe4e51cbbf81e0a9fac396))
* **trellis:** close VPS records foundation ([51c24f7](https://github.com/xiangnan0811/houfeng/commit/51c24f752e96669cecf79fed1ffa55ee8a1e742f))
* **trellis:** close VPS records foundation ([dc0951a](https://github.com/xiangnan0811/houfeng/commit/dc0951a98b752ec93a48c19524288ffa242fbbab))
* **trellis:** record checkpoint 3 CI ([11d7cfa](https://github.com/xiangnan0811/houfeng/commit/11d7cfabf695f6eaacc8c5b5d362c59975bdb36e))

## [0.61.0](https://github.com/xiangnan0811/houfeng/compare/v0.60.1...v0.61.0) (2026-08-02)


### Features

* admit current app runtime contract ([12ceaa0](https://github.com/xiangnan0811/houfeng/commit/12ceaa01d4a90d8e71c614ed1d6d1f340f6830fa))
* converge current app ACL contract ([2cbeb1b](https://github.com/xiangnan0811/houfeng/commit/2cbeb1bbc28faa97b07320086304a0e5ac8f4826))
* converge current app migration baseline ([f2fec02](https://github.com/xiangnan0811/houfeng/commit/f2fec02ea73e30c9036f4142034ebd3b9b5fbb48))
* route app startup through current acl ([0bf7c83](https://github.com/xiangnan0811/houfeng/commit/0bf7c83b34eecf6f8b162c3f65f3aebf92a3dddb))


### Bug Fixes

* harden current app acl review boundaries ([109bc13](https://github.com/xiangnan0811/houfeng/commit/109bc137f28b46c53c08fe7a45d4ae4660c7f35b))
* harden current app acl state classification ([2e6a45a](https://github.com/xiangnan0811/houfeng/commit/2e6a45a2a6f6530e19a221ab0f95afa79b63bf0a))


### Documentation

* **trellis:** rebaseline VPS records program ([d38a8ca](https://github.com/xiangnan0811/houfeng/commit/d38a8cad382667822059188e46afc31f096f8916))
* **trellis:** rebaseline VPS records program ([166b5c0](https://github.com/xiangnan0811/houfeng/commit/166b5c03c9ec62530c800562f185ec9d08e4870f))
* **trellis:** record current app acl closeout evidence ([4798ad4](https://github.com/xiangnan0811/houfeng/commit/4798ad42edd6f445b5e8d050a3699961594414b5))


### CI

* verify current app acl on pg16 ([7858b30](https://github.com/xiangnan0811/houfeng/commit/7858b30c1b4a48eac3d926caababc153790982d0))

## [0.60.1](https://github.com/xiangnan0811/houfeng/compare/v0.60.0...v0.60.1) (2026-08-02)


### Bug Fixes

* **recordplatform:** stop guards on nil renewal ([6584542](https://github.com/xiangnan0811/houfeng/commit/65845425d99be89b1569c37f6b07344a6b916160))
* **recordplatform:** stop guards on nil renewal ([112356a](https://github.com/xiangnan0811/houfeng/commit/112356a53cc1bc2df73e66c0a9ee9ba0a7b46c9e))


### Documentation

* **trellis:** correct foundation migration contract ([92fa271](https://github.com/xiangnan0811/houfeng/commit/92fa271bce320ee9d7184674b9d02da338f55a57))
* **trellis:** correct foundation migration contract ([3251e21](https://github.com/xiangnan0811/houfeng/commit/3251e21ac5a93be4203515f3c295a4a30ffa3961))

## [0.60.0](https://github.com/xiangnan0811/houfeng/compare/v0.59.0...v0.60.0) (2026-08-01)


### Features

* **record-platform:** add app ACL R2 bootstrap command ([732298e](https://github.com/xiangnan0811/houfeng/commit/732298ee6176b7a3b4a988c5b9e8d9114501653f))
* **record-platform:** add app acl r2 bootstrap receipt ([b8c057f](https://github.com/xiangnan0811/houfeng/commit/b8c057f3e074f1682e87cfb9f04ae23706f8120d))
* **record-platform:** add app ACL R2 catalog state classifier ([b610f59](https://github.com/xiangnan0811/houfeng/commit/b610f591f1805ec990e36409da628c91c9062e8b))
* **record-platform:** add app ACL R2 finalizer ([40c7c8c](https://github.com/xiangnan0811/houfeng/commit/40c7c8c19f7eeed62cf4a57f32e7c1c5274c7120))
* **record-platform:** add APP ACL R2 privileged transition ([fc4b338](https://github.com/xiangnan0811/houfeng/commit/fc4b3386751c95d7598bc21e876f98ffecaf2b4d))
* **record-platform:** add app ACL R2 runtime admission ([518b3df](https://github.com/xiangnan0811/houfeng/commit/518b3dfe571ba9329fe4aedf51fceb0378f95249))
* **record-platform:** add delivery primitives ([0f64de8](https://github.com/xiangnan0811/houfeng/commit/0f64de8328742f8112f8a6d1d3cd4481fa6b1233))
* **record-platform:** add isolated app acl r2 codecs ([cc8f056](https://github.com/xiangnan0811/houfeng/commit/cc8f05651fd8b79a7fd942217661565bc52658d1))
* **record-platform:** add isolated migration foundation ([b3c8ecf](https://github.com/xiangnan0811/houfeng/commit/b3c8ecfcc5ca5f1d9637956da5378010efb81aba))
* **record-platform:** add projection CAS functions ([d57d65d](https://github.com/xiangnan0811/houfeng/commit/d57d65d3855b422e63cc250514696e1de4e17bf1))
* **record-platform:** add scoped app migrator CLI ([14618bc](https://github.com/xiangnan0811/houfeng/commit/14618bce8c481def036ebee15505529711c4a1d3))
* **record-platform:** admit direct runtime sessions ([80b563e](https://github.com/xiangnan0811/houfeng/commit/80b563eef6adfe25f569339782411447ab710fe1))
* **record-platform:** bind ACL runtime verifier identity ([e8712f8](https://github.com/xiangnan0811/houfeng/commit/e8712f8682c166d67230af551ad9c0ca4427f772))
* **record-platform:** bind persisted ACL manifests ([2264610](https://github.com/xiangnan0811/houfeng/commit/2264610fb6f9d9d5f11dc61475142f6d242e02c5))
* **record-platform:** compile expected ACL catalog contract ([af06bb6](https://github.com/xiangnan0811/houfeng/commit/af06bb674ad63ff2313addcd5375290b9007323a))
* **record-platform:** compile r1 ACL allowlist ([d72fd64](https://github.com/xiangnan0811/houfeng/commit/d72fd6428e208331e312632e9973eb7cc942bcbe))
* **record-platform:** converge app ACL migrations atomically ([39926d8](https://github.com/xiangnan0811/houfeng/commit/39926d877d9b27d193fc279ddcc590f2f741bee0))
* **record-platform:** encode ACL migration manifests ([5badc74](https://github.com/xiangnan0811/houfeng/commit/5badc74defd352735ee57d9bf428723de3cdebe3))
* **record-platform:** encode ACL privilege manifests ([8fa7591](https://github.com/xiangnan0811/houfeng/commit/8fa759133df0a5eb344ba5b8286f16650f2ffebe))
* **record-platform:** harden r1 ACL catalog admission ([d5f1390](https://github.com/xiangnan0811/houfeng/commit/d5f13904ee41c8b483604cb96cd555b5a6333998))
* **record-platform:** initialize ACL manifest genesis ([34e7a06](https://github.com/xiangnan0811/houfeng/commit/34e7a06a4c1457f40559a5307b378485790c1f4a))
* **record-platform:** provision local domain identity ([44ecde2](https://github.com/xiangnan0811/houfeng/commit/44ecde2842b916a14ef006e7b49219a8c0c382d1))
* **record-platform:** validate ACL manifest chains ([21acda4](https://github.com/xiangnan0811/houfeng/commit/21acda40729b1f5b98b333612dd6a3ed003afd64))
* **record-platform:** validate precreated app roles ([0294b46](https://github.com/xiangnan0811/houfeng/commit/0294b46aea7078ea50ca2a3f1d44d2fc0b574de0))
* **record-platform:** verify effective ACL catalog ([97b679d](https://github.com/xiangnan0811/houfeng/commit/97b679d96ae4de076e42e223d22f8e1a1472c3a0))
* **record-platform:** verify migration ledger checksums ([d1a2d79](https://github.com/xiangnan0811/houfeng/commit/d1a2d79f5e4fd46ffbc257813c898d3a3431793e))
* **record-platform:** verify persisted ACL manifest runtime state ([9af16b7](https://github.com/xiangnan0811/houfeng/commit/9af16b7a0fc89d7d4193d1415ad121ddbbd7e032))
* **recordauth:** add trusted actor policy boundary ([383763f](https://github.com/xiangnan0811/houfeng/commit/383763f14a23a0c2bd448b79e9a57d226ab8eab7))


### Bug Fixes

* **app-acl-r2:** enforce production privilege contracts ([842b5a6](https://github.com/xiangnan0811/houfeng/commit/842b5a6d8e1ac97165ad0449ab3d29e8ff975814))
* **ci:** preserve PG16 JSON event stream ([335cdff](https://github.com/xiangnan0811/houfeng/commit/335cdffef05452f967e3e569e3558c51729b7262))
* **ci:** preserve PG16 JSON event stream ([98544e5](https://github.com/xiangnan0811/houfeng/commit/98544e56ba70b3db25581df4af9fc740e296d997))
* **ci:** remove PG16 runner ripgrep dependency ([99dea1f](https://github.com/xiangnan0811/houfeng/commit/99dea1fe73f084589a198c964ee32bd7982e3c88))
* **deploy:** harden compose role and DSN setup ([45ff6b7](https://github.com/xiangnan0811/houfeng/commit/45ff6b7f25e6cc25731b9fa00a7bc6c096a0fefe))
* **deploy:** preserve database name round trips ([6f2a88e](https://github.com/xiangnan0811/houfeng/commit/6f2a88e73caa5015c3708b7296bc778c59af91eb))
* **deploy:** separate compose database principals ([66ddfa4](https://github.com/xiangnan0811/houfeng/commit/66ddfa48e9591e28f14521ed6140d04fcb107dd2))
* **migrate:** use read-compatible M2 finalizer locks ([3dc3c48](https://github.com/xiangnan0811/houfeng/commit/3dc3c481d0f2d948dd493ace1a7a78080327c5f5))
* **migrate:** verify all application ACL namespaces ([0984540](https://github.com/xiangnan0811/houfeng/commit/09845403df0380a93113716cba8004ec068bbfa8))
* **record-platform:** align pgcrypto receipt identity ([fb22b93](https://github.com/xiangnan0811/houfeng/commit/fb22b93ee0ecb3833362c63ea3645dc47bec5b86))
* **record-platform:** avoid reserved constraint alias ([cd21f39](https://github.com/xiangnan0811/houfeng/commit/cd21f394f3ab5324d8dc25f105148f707623b42b))
* **record-platform:** bind ACL runtime session identity ([b85fc56](https://github.com/xiangnan0811/houfeng/commit/b85fc56b83cf90c9f41c6cc9eaf5434e8de28896))
* **record-platform:** freeze legacy app ACL r1 sources ([6e61bf8](https://github.com/xiangnan0811/houfeng/commit/6e61bf8f8c0c56e317aec1e15086d49f66fd1e7b))
* **record-platform:** harden delivery primitives ([d1ec0c5](https://github.com/xiangnan0811/houfeng/commit/d1ec0c5698d3ec9e7f9f7fc9bcca49823c243fb3))
* **record-platform:** harden R2 verifier ownership boundary ([734a19d](https://github.com/xiangnan0811/houfeng/commit/734a19dd931cf42bb6fcfe00109081403ae6038b))
* **record-platform:** preserve frozen r1 acl surfaces ([e75bde2](https://github.com/xiangnan0811/houfeng/commit/e75bde2f8dbf065ce2b7d733d588cc00dfea598d))
* **record-platform:** preserve R2 catalog read errors ([0ea37e5](https://github.com/xiangnan0811/houfeng/commit/0ea37e53db3fa1b77b20787b62743917b4ba92f0))
* **record-platform:** read R2 helper ACLs by OID ([393d7f3](https://github.com/xiangnan0811/houfeng/commit/393d7f3932058b22d87a1f938a0b662da42aa16a))
* **record-platform:** separate R2 objects from frozen R1 ownership ([5582560](https://github.com/xiangnan0811/houfeng/commit/55825606b825a39a426f993378c249994023a3af))


### Documentation

* **record-platform:** align pgcrypto receipt contract ([13a7892](https://github.com/xiangnan0811/houfeng/commit/13a78925e48cf1b4d9945e4c284af0067f53fdfb))
* **record-platform:** pin pgcrypto identity formatter ([2fad6d5](https://github.com/xiangnan0811/houfeng/commit/2fad6d547e6d726de3b57047291b666f690de917))
* **spec:** align app ACL runtime error contract ([cc59844](https://github.com/xiangnan0811/houfeng/commit/cc59844fecd5ce96759983cf9255b65279b66e20))
* **trellis:** align app ACL R2 bootstrap contract ([485effd](https://github.com/xiangnan0811/houfeng/commit/485effd0d62433471cf72d777c899336f322f99c))
* **trellis:** align app ACL R2 execution governance ([d107a96](https://github.com/xiangnan0811/houfeng/commit/d107a9626cb971e7c7b04d17c34eb11b96453d08))
* **trellis:** align R2 finalizer read locks ([5d5cd92](https://github.com/xiangnan0811/houfeng/commit/5d5cd9280a04b3571a21474f2f3c17ae17e93f6f))
* **trellis:** capture ACL catalog verifier contract ([c1b0b3d](https://github.com/xiangnan0811/houfeng/commit/c1b0b3d36c810a8bada14e30c644e0d1ae320fe1))
* **trellis:** clarify ACL owner checks ([891fdf2](https://github.com/xiangnan0811/houfeng/commit/891fdf2a27d63766f1685e0c90fd0147edf53fe2))
* **trellis:** close Slice 7 ruleset preflight gaps ([f573cda](https://github.com/xiangnan0811/houfeng/commit/f573cdaa83c8b097b342a0bf64cfe8ff06acb151))
* **trellis:** correct app ACL R2 finalizer ordering ([5aa9fd6](https://github.com/xiangnan0811/houfeng/commit/5aa9fd668ec748088b2e0f6bfc462c66b54ae34d))
* **trellis:** define app acl r2 continuity boundary ([d56f3ab](https://github.com/xiangnan0811/houfeng/commit/d56f3ab5a16e37fb59fa33f9c9580a06da343e53))
* **trellis:** define app projector CAS contract ([a670c5a](https://github.com/xiangnan0811/houfeng/commit/a670c5a9ca4f7716ebc416f2f30bae7c8515c78c))
* **trellis:** fix app ACL R2 Slice 7 admission ([36dbd18](https://github.com/xiangnan0811/houfeng/commit/36dbd18e63a01299604fa0de99fa6c4cedfee9e2))
* **trellis:** fix app ACL R2 Slice 7 required checks ([3f92645](https://github.com/xiangnan0811/houfeng/commit/3f926451c46a9f9fecb3958a77a1754fd0a7215e))
* **trellis:** make Slice 7 protection additive ([8250f3a](https://github.com/xiangnan0811/houfeng/commit/8250f3a7facd6d9b7452a6d36631655d595d989f))
* **trellis:** persist VPS detail experience plan ([ff12678](https://github.com/xiangnan0811/houfeng/commit/ff12678713c2e563fcb8625fef3a8572cc0b2121))
* **trellis:** plan app ACL R2 privileged transition ([ee80fd4](https://github.com/xiangnan0811/houfeng/commit/ee80fd40cc20dfc8e136ff393ef90f2b64177fa3))
* **trellis:** plan app ACL runtime handoff ([fa7ed0e](https://github.com/xiangnan0811/houfeng/commit/fa7ed0e4b386819f8da3f241b4e731bb77ddf5dc))
* **trellis:** record app acl r2 slice 3 evidence ([683af52](https://github.com/xiangnan0811/houfeng/commit/683af52ac63c42fac078e3d5543d57e45c48d726))
* **trellis:** record app ACL R2 slice 4 evidence ([0102490](https://github.com/xiangnan0811/houfeng/commit/0102490da96803f985ae44ba54a6fe78a2d4841f))
* **trellis:** record app ACL R2 slice 6 evidence ([e6b500e](https://github.com/xiangnan0811/houfeng/commit/e6b500e135b1785a83cefd38f829fa4cb0e43bbd))
* **trellis:** record projector CAS evidence ([e7a4e5c](https://github.com/xiangnan0811/houfeng/commit/e7a4e5c8e56c5d5ba2a2030756f3114e51afa3e2))
* **trellis:** resolve app ACL R2 Slice 7 admission ([5ba10ad](https://github.com/xiangnan0811/houfeng/commit/5ba10ad638047f00543d0608166a87b36f6c1bae))

## [0.59.0](https://github.com/xiangnan0811/houfeng/compare/v0.58.9...v0.59.0) (2026-07-12)


### Features

* add global command audit backend ([487ee17](https://github.com/xiangnan0811/houfeng/commit/487ee17a49e522bf0f88bf9600ea63dcba6a3479))
* add global command audit center ([3089837](https://github.com/xiangnan0811/houfeng/commit/3089837a0e02d32f03fa47af2d630b95c178f817))
* **web:** add command audit center ([d70d1e6](https://github.com/xiangnan0811/houfeng/commit/d70d1e6dfbc2cf6e4a8c9497c4b5abfb51f869bb))


### Bug Fixes

* harden command audit review findings ([9ebb2f9](https://github.com/xiangnan0811/houfeng/commit/9ebb2f9f3de9923407d326e0dbc101d0f443955a))


### Documentation

* **task:** record command audit implementation ([8aeac03](https://github.com/xiangnan0811/houfeng/commit/8aeac032a4f1157408c2e23f91998f6e9f03df21))
* **task:** record command audit review ([8a9685a](https://github.com/xiangnan0811/houfeng/commit/8a9685a35121e0b982393771d52c29ab8d79ff7e))
* **task:** record delivery handoff ([e9c74d2](https://github.com/xiangnan0811/houfeng/commit/e9c74d2a9d0919d54f258eb48ac6737b5d8c96f5))

## [0.58.9](https://github.com/xiangnan0811/houfeng/compare/v0.58.8...v0.58.9) (2026-07-12)


### Documentation

* **task:** record frontend audit integration verification ([d26fea1](https://github.com/xiangnan0811/houfeng/commit/d26fea17766a47521cdd53502ab82552cc8155f5))
* **task:** record Task 10 staging verification ([0014f6d](https://github.com/xiangnan0811/houfeng/commit/0014f6d54b066984311c7ede7b5ea70ebacba9a8))

## [0.58.8](https://github.com/xiangnan0811/houfeng/compare/v0.58.7...v0.58.8) (2026-07-12)


### Bug Fixes

* **web:** keep empty template groups renderable ([4dc8b1a](https://github.com/xiangnan0811/houfeng/commit/4dc8b1a5b4c7a8caa57f354e433ae808c8926ee0))
* **web:** keep empty template groups renderable ([70e83f9](https://github.com/xiangnan0811/houfeng/commit/70e83f96a94f0e6d9202052960ff25c6185ed21e))

## [0.58.7](https://github.com/xiangnan0811/houfeng/compare/v0.58.6...v0.58.7) (2026-07-12)


### Bug Fixes

* **web:** keep custom scenario templates reachable ([092b232](https://github.com/xiangnan0811/houfeng/commit/092b2324b8b54090a509628991bf72906c48e8e7))
* **web:** keep custom scenario templates reachable ([c3186a2](https://github.com/xiangnan0811/houfeng/commit/c3186a243403988a7d6036bda9b497816e29d1df))

## [0.58.6](https://github.com/xiangnan0811/houfeng/compare/v0.58.5...v0.58.6) (2026-07-11)


### Bug Fixes

* **web:** correlate staging resource errors ([a067332](https://github.com/xiangnan0811/houfeng/commit/a0673320344a171dcfad04a12019d751b73ab08e))
* **web:** correlate staging resource errors ([af3faf8](https://github.com/xiangnan0811/houfeng/commit/af3faf82034c6292349bbe5b2c6fef35f20955d4))

## [0.58.5](https://github.com/xiangnan0811/houfeng/compare/v0.58.4...v0.58.5) (2026-07-11)


### Documentation

* **spec:** align frontend quality contracts ([ad33ada](https://github.com/xiangnan0811/houfeng/commit/ad33adaba0d38a67bb241e12f06d1a1623cb99da))
* **task:** record quality ratchet baseline ([bbb4576](https://github.com/xiangnan0811/houfeng/commit/bbb457694c6554eb0a89862bfe72d7910ff32a0f))


### Build System

* **web:** enforce bundle and CSS budgets ([6661f7e](https://github.com/xiangnan0811/houfeng/commit/6661f7e8420a58f655114bc6bea4d61037ad7c27))
* **web:** enforce scoped type-aware lint ([8f8f6c4](https://github.com/xiangnan0811/houfeng/commit/8f8f6c4dcf5c3b10bb67b57a2c70cfa60cdd7ab7))
* **web:** pin browser and coverage tooling ([c4ee4e6](https://github.com/xiangnan0811/houfeng/commit/c4ee4e61d2315fcc5cf6b4ea3a1d5af23af99ce8))


### CI

* **web:** enforce frontend quality ratchets ([03c6acb](https://github.com/xiangnan0811/houfeng/commit/03c6acb6baea6fc78214063e55ac7de870cf8cf4))
* **web:** require browser and staging audit gates ([e8b3125](https://github.com/xiangnan0811/houfeng/commit/e8b31259333a88e9f2234816aca7b02074b4d66c))

## [0.58.4](https://github.com/xiangnan0811/houfeng/compare/v0.58.3...v0.58.4) (2026-07-11)


### Bug Fixes

* **events:** isolate wide table overflow ([507a7a0](https://github.com/xiangnan0811/houfeng/commit/507a7a09abafa017a7cef01ceb1c1ad2e82d3aa6))


### Documentation

* **css:** record owner contracts and verification ([9856a94](https://github.com/xiangnan0811/houfeng/commit/9856a94bd058bb127e26cef72e5284632839a5d9))

## [0.58.3](https://github.com/xiangnan0811/houfeng/compare/v0.58.2...v0.58.3) (2026-07-11)


### Bug Fixes

* **asset-decisions:** preserve focus during revalidation ([4ff93c4](https://github.com/xiangnan0811/houfeng/commit/4ff93c46f31dfce845f05741800e7f2416f39440))


### Documentation

* **asset-decisions:** record domain ownership contracts ([f861d64](https://github.com/xiangnan0811/houfeng/commit/f861d6424094655fa3e6c78ccc01de3ce5b849ab))
* **task:** detail asset decisions domain split ([4bdd9bb](https://github.com/xiangnan0811/houfeng/commit/4bdd9bb9acf827da7504e6f9abfbd49abe995209))
* **task:** link asset decisions pull request ([cf6a20a](https://github.com/xiangnan0811/houfeng/commit/cf6a20a88767c7f3ab6bfe643170f15976c47ac6))
* **task:** record Task 7 release verification ([bf31079](https://github.com/xiangnan0811/houfeng/commit/bf31079738d1dedfc1672fbd30e6781c3cbfb720))

## [0.58.2](https://github.com/xiangnan0811/houfeng/compare/v0.58.1...v0.58.2) (2026-07-11)


### Bug Fixes

* **web:** close narrow viewport workflow gaps ([2f82f29](https://github.com/xiangnan0811/houfeng/commit/2f82f29b74af751e8faf3ee9b73ca2cffe461bc1))
* **web:** close responsive accessibility gaps ([0802a04](https://github.com/xiangnan0811/houfeng/commit/0802a04af57130a64513c14317710b121a080c3a))
* **web:** isolate provider table overflow ([299fdce](https://github.com/xiangnan0811/houfeng/commit/299fdcedddf63e2a5bd02f8b75824fb0f62bbdd6))
* **web:** keep narrow tabs and asset commands readable ([7578b90](https://github.com/xiangnan0811/houfeng/commit/7578b909243614dbf0afec4ab44d959d81d1de55))
* **web:** preserve light-theme asset context contrast ([30a99db](https://github.com/xiangnan0811/houfeng/commit/30a99dbd755bcffbfea9e14d8c43561b04a9b190))
* **web:** wait for committed tab selection before scrolling ([88d8ed2](https://github.com/xiangnan0811/houfeng/commit/88d8ed23b03579db6bbff553c492c4d929bf5a2c))


### Documentation

* **spec:** record responsive overflow contracts ([a727b55](https://github.com/xiangnan0811/houfeng/commit/a727b55e5422e8bf690c81d2ccfc3a670cfd4cd6))
* **spec:** require committed tab selection before scrolling ([74d9848](https://github.com/xiangnan0811/houfeng/commit/74d98489f56bdc8457e32de4cdbb786abc950df0))
* **task:** detail responsive workflow repair ([e68b226](https://github.com/xiangnan0811/houfeng/commit/e68b2269d0ef474b5d635162eeeed36e638ba6f6))
* **task:** link responsive workflow pull request ([6c0f02c](https://github.com/xiangnan0811/houfeng/commit/6c0f02ca3326f8317284f18b58802fa0ff777026))
* **task:** record Task 6 release verification ([5a06d62](https://github.com/xiangnan0811/houfeng/commit/5a06d62b5af72491264ed259cb5225a640a2fb74))

## [0.58.1](https://github.com/xiangnan0811/houfeng/compare/v0.58.0...v0.58.1) (2026-07-11)


### Bug Fixes

* **web:** expose native field accessibility state ([b96ffc8](https://github.com/xiangnan0811/houfeng/commit/b96ffc8247b5f755834f129dbbca37bce658d58d))
* **web:** harden light theme state contrast ([1380089](https://github.com/xiangnan0811/houfeng/commit/138008982f34c21b87cd417d9eba6e6e3824e472))
* **web:** meet accessible state contrast ([3133961](https://github.com/xiangnan0811/houfeng/commit/313396158ff9fcfa101b22515b8f495d9841c93c))
* **web:** restore native interaction contracts ([df5669e](https://github.com/xiangnan0811/houfeng/commit/df5669e039a82641df1e484c411f2236fd001d4b))
* **web:** restore shell and row keyboard paths ([f3fd4e0](https://github.com/xiangnan0811/houfeng/commit/f3fd4e053137047924e555d6b87afcf81fd60f43))
* **web:** separate tabs from segmented choices ([dd55783](https://github.com/xiangnan0811/houfeng/commit/dd55783cf547744afe55f1acf75a0828ddb3fa4d))


### Documentation

* **spec:** record accessible interaction contracts ([bc93f52](https://github.com/xiangnan0811/houfeng/commit/bc93f52fd5b2faba890c44dc499a58cbf4dd274a))
* **task:** record final browser rerun ([61c28a2](https://github.com/xiangnan0811/houfeng/commit/61c28a228c808aff0f8c938baedad0e8b84e5db8))
* **task:** record theme menu tab flow ([0c18bda](https://github.com/xiangnan0811/houfeng/commit/0c18bdae5dd43b025576d2f6efda2f78f6ed1bbc))
* **trellis:** detail frontend quality ratchets plan ([07a9a77](https://github.com/xiangnan0811/houfeng/commit/07a9a77af050d1a5d7b3cc155e597d8f80dc10be))
* **trellis:** detail frontend quality ratchets plan ([6f79f72](https://github.com/xiangnan0811/houfeng/commit/6f79f72fb5c13291b77fd0e5062e63566eef006b))
* **trellis:** record frontend Gate A evidence ([f0c23af](https://github.com/xiangnan0811/houfeng/commit/f0c23af3d4c2929a2e995f854020e4500522d767))

## [0.58.0](https://github.com/xiangnan0811/houfeng/compare/v0.57.5...v0.58.0) (2026-07-10)


### Features

* **security:** enforce shared strict CSP ([254959a](https://github.com/xiangnan0811/houfeng/commit/254959abd2e6f5b1a2a8cd738c6fd9a6a507f848))
* **security:** enforce strict frontend CSP ([89c2572](https://github.com/xiangnan0811/houfeng/commit/89c25720cae985c72dd78e024a0e7947186ba2a8))


### Bug Fixes

* **build:** expose shared CSP policy to web stage ([d2be9c0](https://github.com/xiangnan0811/houfeng/commit/d2be9c0213d958b52894023345a57e2eca70f01e))


### Documentation

* **spec:** record strict CSP contract ([50aa3dd](https://github.com/xiangnan0811/houfeng/commit/50aa3dd9634a7f7202f9238b7ff6a6691bf22701))

## [0.57.5](https://github.com/xiangnan0811/houfeng/compare/v0.57.4...v0.57.5) (2026-07-10)


### Bug Fixes

* **web:** add shell error recovery ([54feae7](https://github.com/xiangnan0811/houfeng/commit/54feae7ee4027e6ce213dd73ebcfaf81016b3328))
* **web:** keep shell summary fresh and honest ([2432833](https://github.com/xiangnan0811/houfeng/commit/2432833ecd5bdfadcf6c3577af2d29aa33570c8b))
* **web:** make shell status honest and recoverable ([a79677b](https://github.com/xiangnan0811/houfeng/commit/a79677bfec89f0abf393c09a82116d0b4cb60efd))

## [0.57.4](https://github.com/xiangnan0811/houfeng/compare/v0.57.3...v0.57.4) (2026-07-10)


### Bug Fixes

* **web:** establish dashboard trust model ([99a8959](https://github.com/xiangnan0811/houfeng/commit/99a89590fbf47f4d3fcf74263756451b7c9070cc))
* **web:** restore dashboard command surface ([5f5884a](https://github.com/xiangnan0811/houfeng/commit/5f5884a8738cdb7e7da1bd07de408a42c5c6a43b))
* **web:** restore trustworthy dashboard decisions ([afa0ef7](https://github.com/xiangnan0811/houfeng/commit/afa0ef71354f5ee01e7d867ad4b3856b8d9c471a))

## [0.57.3](https://github.com/xiangnan0811/houfeng/compare/v0.57.2...v0.57.3) (2026-07-10)


### Bug Fixes

* **web:** make modal behavior stack aware ([8214174](https://github.com/xiangnan0811/houfeng/commit/82141746a6cf1249f6b2cdbf20e4c141333a9ffe))
* **web:** make modal behavior stack aware ([ba39024](https://github.com/xiangnan0811/houfeng/commit/ba39024ca485612d19d5266340ddfbcab629e18d))


### Documentation

* **trellis:** plan comprehensive frontend repair program ([421d363](https://github.com/xiangnan0811/houfeng/commit/421d363502be3125f502f56daa7f2583b19158ad))
* **trellis:** split frontend repair program into child tasks ([863f191](https://github.com/xiangnan0811/houfeng/commit/863f191803da04498fc495851624f1a8cdf2c70c))


### Build System

* **web:** isolate verification environment ([b791103](https://github.com/xiangnan0811/houfeng/commit/b791103b55cef38cbe225292e48eaedde87916b9))
* **web:** isolate verification environment ([486d5bf](https://github.com/xiangnan0811/houfeng/commit/486d5bf08ecf0b3dd3436ada1157f6681b601770))

## [0.57.2](https://github.com/xiangnan0811/houfeng/compare/v0.57.1...v0.57.2) (2026-07-09)


### Bug Fixes

* **web:** polish settings and login UI review fixes ([d36e04e](https://github.com/xiangnan0811/houfeng/commit/d36e04e6a05bcad588d94e0024ec27841cf3fdc5))
* **web:** polish settings and login UI review fixes ([452b3a1](https://github.com/xiangnan0811/houfeng/commit/452b3a175990e96ba2d063cf2db656d93872c3fa))

## [0.57.1](https://github.com/xiangnan0811/houfeng/compare/v0.57.0...v0.57.1) (2026-07-08)


### Build System

* **release:** publish asset-decisions closeout image ([b21a538](https://github.com/xiangnan0811/houfeng/commit/b21a538dc5437292729b0534e54d617362d09128))
* **release:** publish asset-decisions closeout image ([646dbc1](https://github.com/xiangnan0811/houfeng/commit/646dbc12c58111e28633f627495cf56ef67a7434))

## [0.57.0](https://github.com/xiangnan0811/houfeng/compare/v0.56.15...v0.57.0) (2026-07-07)


### Features

* **web:** 统一视觉统计卡片与工作台概览 ([180674c](https://github.com/xiangnan0811/houfeng/commit/180674c24ac5f1c257948390ca184b6f83ab7779))
* **web:** 统一视觉统计卡片与工作台概览 ([3cbb5bf](https://github.com/xiangnan0811/houfeng/commit/3cbb5bf11d1f89c44407672675d7e7fc95ef7282))


### Bug Fixes

* **web:** stabilize VPS actions menu listener ([773f21a](https://github.com/xiangnan0811/houfeng/commit/773f21a24078bd3dc41f5904bcb8de1ee47d4649))

## [0.56.15](https://github.com/xiangnan0811/houfeng/compare/v0.56.14...v0.56.15) (2026-07-06)


### Bug Fixes

* **asset-decisions:** 修复底稿操作入口 ([f8e9b5a](https://github.com/xiangnan0811/houfeng/commit/f8e9b5a7a7df0f3eaa077b0e075b123c444c5903))
* **asset-decisions:** 修复详情面板与记录草稿 ([29c7a84](https://github.com/xiangnan0811/houfeng/commit/29c7a844addb70ea6a9023e93c8ff2148e1a6046))


### Documentation

* **spec:** 合并资产决策补丁为通用设计契约 ([9bfaf0f](https://github.com/xiangnan0811/houfeng/commit/9bfaf0f158f99222966aff6b5184aa1f894bc8ac))

## [0.56.14](https://github.com/xiangnan0811/houfeng/compare/v0.56.13...v0.56.14) (2026-07-04)


### Bug Fixes

* **asset-decisions:** 修复记录封面使用残缺解析函数的问题 ([0f243eb](https://github.com/xiangnan0811/houfeng/commit/0f243eb5def1d24e3a718aba83d411decd896230))
* **asset-decisions:** 修复闭环异常风险标签不显示的问题 ([a4e3df1](https://github.com/xiangnan0811/houfeng/commit/a4e3df113ac3951207d01255a4cff353d4649dbc))

## [0.56.13](https://github.com/xiangnan0811/houfeng/compare/v0.56.12...v0.56.13) (2026-07-02)


### Bug Fixes

* complete asset decision workflow ([b66bf5f](https://github.com/xiangnan0811/houfeng/commit/b66bf5fa825b6a84434ec4ce9236caf80caca455))
* complete asset decision workflow ([b3a53d7](https://github.com/xiangnan0811/houfeng/commit/b3a53d70b8b6d2aefd5416d5498e9f5e4b80e9c2))

## [0.56.12](https://github.com/xiangnan0811/houfeng/compare/v0.56.11...v0.56.12) (2026-07-02)


### Bug Fixes

* refine asset decision workbench ux ([b5e4805](https://github.com/xiangnan0811/houfeng/commit/b5e4805d105423c7d05f0f4e53db37b3fb1ce8b6))
* refine asset decision workbench ux ([33bf6f6](https://github.com/xiangnan0811/houfeng/commit/33bf6f6b6ea2f2b2984be4d239e610e47bc52577))

## [0.56.11](https://github.com/xiangnan0811/houfeng/compare/v0.56.10...v0.56.11) (2026-07-02)


### Bug Fixes

* simplify asset decision modal density ([5b8bbb5](https://github.com/xiangnan0811/houfeng/commit/5b8bbb55809c745464ded2bd0c3e8c03d0f325e7))
* simplify asset decision modal density ([e5cd15a](https://github.com/xiangnan0811/houfeng/commit/e5cd15a8be1c6297d9803771f03b5e34346945ba))

## [0.56.10](https://github.com/xiangnan0811/houfeng/compare/v0.56.9...v0.56.10) (2026-07-01)


### Bug Fixes

* simplify asset decision modal follow-up panels ([9a9cd80](https://github.com/xiangnan0811/houfeng/commit/9a9cd80143a44ec3c5e608b97fc5573bcbf1de38))
* simplify asset decision modal follow-up panels ([45890f7](https://github.com/xiangnan0811/houfeng/commit/45890f746e90e8db1ba8091dc90015e5701bcb35))

## [0.56.9](https://github.com/xiangnan0811/houfeng/compare/v0.56.8...v0.56.9) (2026-07-01)


### Bug Fixes

* cap asset decision modal previews ([#314](https://github.com/xiangnan0811/houfeng/issues/314)) ([df020a7](https://github.com/xiangnan0811/houfeng/commit/df020a7b1f0158ade5296373717153d0c314146d))

## [0.56.8](https://github.com/xiangnan0811/houfeng/compare/v0.56.7...v0.56.8) (2026-07-01)


### Bug Fixes

* tighten asset decision modal covers ([#312](https://github.com/xiangnan0811/houfeng/issues/312)) ([09d617f](https://github.com/xiangnan0811/houfeng/commit/09d617f8a3465fef44ea6a74ec3f652d2027178e))

## [0.56.7](https://github.com/xiangnan0811/houfeng/compare/v0.56.6...v0.56.7) (2026-07-01)


### Bug Fixes

* simplify asset decision detail panels ([4305d5f](https://github.com/xiangnan0811/houfeng/commit/4305d5f89678fccda2f08dba3a0ae3084f0d8de8))

## [0.56.6](https://github.com/xiangnan0811/houfeng/compare/v0.56.5...v0.56.6) (2026-07-01)


### Bug Fixes

* deep clean asset decision workbench ([c3327c7](https://github.com/xiangnan0811/houfeng/commit/c3327c75d41238b60965b8eddf60f6dd030c9f06))
* deep clean asset decision workbench ([d6ffb18](https://github.com/xiangnan0811/houfeng/commit/d6ffb18238f7d9a11b4639df2cfb4696fbb2ff2b))

## [0.56.5](https://github.com/xiangnan0811/houfeng/compare/v0.56.4...v0.56.5) (2026-07-01)


### Bug Fixes

* simplify asset decision workbench defaults ([9785794](https://github.com/xiangnan0811/houfeng/commit/9785794008e8d77ee7c0b60d343d98a6b5a86aeb))
* simplify asset decision workbench defaults ([bdacc85](https://github.com/xiangnan0811/houfeng/commit/bdacc851f5bd3644e0c8dc35c241525f2c80dd43))

## [0.56.4](https://github.com/xiangnan0811/houfeng/compare/v0.56.3...v0.56.4) (2026-07-01)


### Bug Fixes

* refine asset decision modal defaults ([cd99419](https://github.com/xiangnan0811/houfeng/commit/cd9941920957060f631ce6d4ed9c05e57428992b))

## [0.56.3](https://github.com/xiangnan0811/houfeng/compare/v0.56.2...v0.56.3) (2026-07-01)


### Bug Fixes

* declutter asset decision workbench ([d5a7149](https://github.com/xiangnan0811/houfeng/commit/d5a714959245a4a74e699612ad28ddc971022ec4))
* declutter asset decision workbench ([3104b0e](https://github.com/xiangnan0811/houfeng/commit/3104b0e16ac1de308c706f0d819c9f8090923916))

## [0.56.2](https://github.com/xiangnan0811/houfeng/compare/v0.56.1...v0.56.2) (2026-07-01)


### Bug Fixes

* simplify asset decision detail modals ([77fd443](https://github.com/xiangnan0811/houfeng/commit/77fd443f2d9acafb0eb26e097d4bf974cc35ebfe))


### Documentation

* **task:** plan asset decision modal simplification ([10a894b](https://github.com/xiangnan0811/houfeng/commit/10a894b41cd5384e0313faf7bb1d31ebef197985))

## [0.56.1](https://github.com/xiangnan0811/houfeng/compare/v0.56.0...v0.56.1) (2026-07-01)


### Bug Fixes

* clarify asset decision detail dialogs ([8aeedfa](https://github.com/xiangnan0811/houfeng/commit/8aeedfa2c53c264674def6b4c7d23e994bd02426))
* clarify asset decision detail dialogs ([0db5686](https://github.com/xiangnan0811/houfeng/commit/0db56862764991499896557d4fd01c4b527a72bb))


### Documentation

* **task:** plan asset decision dialog redesign ([99b4bfa](https://github.com/xiangnan0811/houfeng/commit/99b4bfa9327b3d333863a62f099d67790b73ab66))

## [0.56.0](https://github.com/xiangnan0811/houfeng/compare/v0.55.7...v0.56.0) (2026-07-01)


### Features

* redesign asset decisions workbench ([07b10b3](https://github.com/xiangnan0811/houfeng/commit/07b10b37cd2d922636edf67e67e33e547d2aff87))

## [0.55.7](https://github.com/xiangnan0811/houfeng/compare/v0.55.6...v0.55.7) (2026-06-30)


### Bug Fixes

* backfill vps state combinations before constraint ([03699f0](https://github.com/xiangnan0811/houfeng/commit/03699f0df5484a57f65237cae5119578aa2e01cd))
* backfill VPS state combinations before constraint ([ae4d280](https://github.com/xiangnan0811/houfeng/commit/ae4d28082cdf36d687f08671b8d9293a85d85894))

## [0.55.6](https://github.com/xiangnan0811/houfeng/compare/v0.55.5...v0.55.6) (2026-06-30)


### Bug Fixes

* align state lifecycle contracts ([39271b6](https://github.com/xiangnan0811/houfeng/commit/39271b690090195e32a5569019552302bcea4450))
* close lifecycle state consistency gaps ([fb56baf](https://github.com/xiangnan0811/houfeng/commit/fb56bafbce3080d0957830970445ff28daf669d7))
* close lifecycle state gaps ([127a5cb](https://github.com/xiangnan0811/houfeng/commit/127a5cbe281e54ddddf927767d716edc895e6425))
* close lifecycle state gaps ([ec00ea3](https://github.com/xiangnan0811/houfeng/commit/ec00ea31844dd643a0cadd47f9c53e3d2bfca356))
* validate incident threshold order ([a476551](https://github.com/xiangnan0811/houfeng/commit/a476551b0dc87fbe3fd2f2b7e3455469e8837014))


### Documentation

* record lifecycle state closure review ([1bd9774](https://github.com/xiangnan0811/houfeng/commit/1bd97740cf6bcc40d17e3296357c1b02045ab4ff))

## [0.55.5](https://github.com/xiangnan0811/houfeng/compare/v0.55.4...v0.55.5) (2026-06-29)


### Bug Fixes

* **web:** unify VPS detail attention states ([458b33f](https://github.com/xiangnan0811/houfeng/commit/458b33f7b020d5c261bcb728e31ff6d5eb4cdc5c))

## [0.55.4](https://github.com/xiangnan0811/houfeng/compare/v0.55.3...v0.55.4) (2026-06-29)


### Documentation

* document Debian minisign upgrade recovery ([867fdeb](https://github.com/xiangnan0811/houfeng/commit/867fdeb89aa305885f8c4701530ee64bbdfaf4a5))

## [0.55.3](https://github.com/xiangnan0811/houfeng/compare/v0.55.2...v0.55.3) (2026-06-29)


### Documentation

* explain stale minisign installer commands ([#286](https://github.com/xiangnan0811/houfeng/issues/286)) ([10b2d3a](https://github.com/xiangnan0811/houfeng/commit/10b2d3a9bd76c5bc88f014c4f89ae40058702634))

## [0.55.2](https://github.com/xiangnan0811/houfeng/compare/v0.55.1...v0.55.2) (2026-06-29)


### Bug Fixes

* move VPS attention states into current judgement ([4c2b0a4](https://github.com/xiangnan0811/houfeng/commit/4c2b0a478ddbd69ae46fd178eac9c26e374fb736))

## [0.55.1](https://github.com/xiangnan0811/houfeng/compare/v0.55.0...v0.55.1) (2026-06-29)


### Bug Fixes

* recover missing minisign in installer ([bb72bad](https://github.com/xiangnan0811/houfeng/commit/bb72badcd04ea389c5e6d586d5713246cd88b379))

## [0.55.0](https://github.com/xiangnan0811/houfeng/compare/v0.54.6...v0.55.0) (2026-06-29)


### Features

* redesign VPS detail page ([38351d1](https://github.com/xiangnan0811/houfeng/commit/38351d1741f9cd92cd3fdf5458655905152041ac))

## [0.54.6](https://github.com/xiangnan0811/houfeng/compare/v0.54.5...v0.54.6) (2026-06-26)


### Bug Fixes

* enforce sync auth and command governance ([1d9df82](https://github.com/xiangnan0811/houfeng/commit/1d9df820d749b2a883a15cd9a9c1d160f0f9cd0c))

## [0.54.5](https://github.com/xiangnan0811/houfeng/compare/v0.54.4...v0.54.5) (2026-06-26)


### Bug Fixes

* remediate security review findings ([48f3f36](https://github.com/xiangnan0811/houfeng/commit/48f3f363c4025969a938fe20998b5ba3047070a9))

## [0.54.4](https://github.com/xiangnan0811/houfeng/compare/v0.54.3...v0.54.4) (2026-06-24)


### Documentation

* record release cleanup guidance ([6faa1bf](https://github.com/xiangnan0811/houfeng/commit/6faa1bf19ec1d58a853ec561f425ee8335176c31))
* record release cleanup guidance ([78e3751](https://github.com/xiangnan0811/houfeng/commit/78e37515cccabd024efd21c3c1126584f6a86f47))

## [0.54.3](https://github.com/xiangnan0811/houfeng/compare/v0.54.2...v0.54.3) (2026-06-24)


### Bug Fixes

* remediate security review findings ([d28c208](https://github.com/xiangnan0811/houfeng/commit/d28c2088dfb46362aa4673f6a04d0bfc45cc3d9b))
* remediate security review findings ([aef0d32](https://github.com/xiangnan0811/houfeng/commit/aef0d32b1c7f62db00c7b46bde846fbe98020191))
* stabilize asset decision renewal tests ([7908db0](https://github.com/xiangnan0811/houfeng/commit/7908db0099b6cb5720edab9b6c69a0f65d0bcf2a))

## [0.54.2](https://github.com/xiangnan0811/houfeng/compare/v0.54.1...v0.54.2) (2026-06-11)


### Documentation

* fix stale guidance references ([7634bc3](https://github.com/xiangnan0811/houfeng/commit/7634bc36d449281d8ce3570d06140b109e34c965))
* reset project guidance ([dc4065b](https://github.com/xiangnan0811/houfeng/commit/dc4065b232cd3f24de3dd41769b04d09451e9009))
* reset project guidance ([3b8d1f0](https://github.com/xiangnan0811/houfeng/commit/3b8d1f03241c50227a031314dd145fb5ffb2fe29))

## [0.54.1](https://github.com/xiangnan0811/houfeng/compare/v0.54.0...v0.54.1) (2026-06-11)


### Bug Fixes

* remove monitoring list asset context support ([53d88de](https://github.com/xiangnan0811/houfeng/commit/53d88de83a95e30f14dccad3d2fa55e2dc79c5c2))
* remove monitoring list asset context support ([65b07f3](https://github.com/xiangnan0811/houfeng/commit/65b07f32a447cb1a1de22cb94da2d4a84acb76d8))

## [0.54.0](https://github.com/xiangnan0811/houfeng/compare/v0.53.4...v0.54.0) (2026-06-10)


### Features

* add monitoring instance lifecycle management ([4a6e2a5](https://github.com/xiangnan0811/houfeng/commit/4a6e2a52af7f0aa1615914d4cde3d37981257fd8))
* add monitoring instance lifecycle management ([0168800](https://github.com/xiangnan0811/houfeng/commit/01688000de5db3c062cafd927f67bf1e1a51f616))
* expose monitoring instance management UI ([38d985d](https://github.com/xiangnan0811/houfeng/commit/38d985db99c4e5beddb7f167e63c3ed2b5a39ebb))


### Bug Fixes

* gate archived monitoring instance writes ([ca11676](https://github.com/xiangnan0811/houfeng/commit/ca1167680f7d241c0746a87924dfdac58124486b))

## [0.53.4](https://github.com/xiangnan0811/houfeng/compare/v0.53.3...v0.53.4) (2026-06-10)


### Bug Fixes

* reuse linked monitoring instance for agent upgrade ([3f752c1](https://github.com/xiangnan0811/houfeng/commit/3f752c1c87d17fafd2ab1bf3dfe36cd487e97cc8))

## [0.53.3](https://github.com/xiangnan0811/houfeng/compare/v0.53.2...v0.53.3) (2026-06-10)


### Bug Fixes

* refine IP quality detail coverage ([480c3ea](https://github.com/xiangnan0811/houfeng/commit/480c3eaec2cde816b83b0e420400ef525414845b))

## [0.53.2](https://github.com/xiangnan0811/houfeng/compare/v0.53.1...v0.53.2) (2026-06-10)


### Bug Fixes

* **web:** refine ip quality report UX ([60dc8a2](https://github.com/xiangnan0811/houfeng/commit/60dc8a2e19037a007cfea45cffebe2edf46b0ea1))
* **web:** refine IP quality report UX ([3ba4cfb](https://github.com/xiangnan0811/houfeng/commit/3ba4cfb77426a3d36dfc763ac4a2185527ba91f8))

## [0.53.1](https://github.com/xiangnan0811/houfeng/compare/v0.53.0...v0.53.1) (2026-06-09)


### Bug Fixes

* expand ip quality collection coverage ([1a93942](https://github.com/xiangnan0811/houfeng/commit/1a93942ed56f874acb42e78f59aba0a15edd4bad))
* expand IP quality collection coverage ([5bc03bd](https://github.com/xiangnan0811/houfeng/commit/5bc03bd07d6d7e9b5d32fa1b810fbd7dbaaa4472))

## [0.53.0](https://github.com/xiangnan0811/houfeng/compare/v0.52.2...v0.53.0) (2026-06-09)


### Features

* **web:** add VPS IP quality dashboard ([52ef87a](https://github.com/xiangnan0811/houfeng/commit/52ef87a3bc08d6f0749541fcc33d933739171ab9))
* **web:** add VPS IP quality dashboard ([2dec324](https://github.com/xiangnan0811/houfeng/commit/2dec324296520e6b2e78c61c837a972442a4e40a))

## [0.52.2](https://github.com/xiangnan0811/houfeng/compare/v0.52.1...v0.52.2) (2026-06-09)


### Bug Fixes

* stabilize ip quality collection display ([d074ab7](https://github.com/xiangnan0811/houfeng/commit/d074ab77b8176387f299cc17b5be77ea70e6d304))
* stabilize ip quality collection display ([ab21f58](https://github.com/xiangnan0811/houfeng/commit/ab21f583dd00c3fb550e23e7ef1cd0ec158d982b))

## [0.52.1](https://github.com/xiangnan0811/houfeng/compare/v0.52.0...v0.52.1) (2026-06-09)


### Documentation

* link ip quality backend contract ([0af42a1](https://github.com/xiangnan0811/houfeng/commit/0af42a16ac13bec2d017df93c5c52d8e3e53d01f))
* link IP quality backend contract ([2d14927](https://github.com/xiangnan0811/houfeng/commit/2d14927a9763a1d409b0400fbc21a6554dc54320))

## [0.52.0](https://github.com/xiangnan0811/houfeng/compare/v0.51.1...v0.52.0) (2026-06-08)


### Features

* add vps ip quality agent sync ([c7ca628](https://github.com/xiangnan0811/houfeng/commit/c7ca628e33f3e32c94959701f2bc71b8aa7b56b8))
* add VPS IP quality collection ([48f1f2d](https://github.com/xiangnan0811/houfeng/commit/48f1f2d31ff33eddfbae6c9bc03bc74fd439e0ee))
* expose ip quality in vps and decisions ([94709e8](https://github.com/xiangnan0811/houfeng/commit/94709e8366655f96acfe7c6d588450ad44579308))
* show ip quality in web ui ([eb4cbcf](https://github.com/xiangnan0811/houfeng/commit/eb4cbcf51f13da0522b12000fd11fb54f2a3529d))
* store vps ip quality reports ([967338b](https://github.com/xiangnan0811/houfeng/commit/967338bc3a9ba408ecb821ca7722c9c65367f0fd))


### Documentation

* document ip quality contract ([12796aa](https://github.com/xiangnan0811/houfeng/commit/12796aa2571637ca7806932e20461938cb33baa4))

## [0.51.1](https://github.com/xiangnan0811/houfeng/compare/v0.51.0...v0.51.1) (2026-06-08)


### Bug Fixes

* polish monitoring list display ([442a0d8](https://github.com/xiangnan0811/houfeng/commit/442a0d8fc632fe4c1f5108337ba4e2229e43e6e8))

## [0.51.0](https://github.com/xiangnan0811/houfeng/compare/v0.50.0...v0.51.0) (2026-06-08)


### Features

* harden archived VPS lifecycle UX ([23c374f](https://github.com/xiangnan0811/houfeng/commit/23c374f071d05dbe58bf1dc0fee360f3d191452b))
* harden archived VPS lifecycle UX ([47e9636](https://github.com/xiangnan0811/houfeng/commit/47e96361f4e4b4b32714c061185134aee0f1489a))


### Documentation

* require full PR release delivery flow ([606af8f](https://github.com/xiangnan0811/houfeng/commit/606af8f18bba85d76c14bc81310e57502a2253e4))

## [0.50.0](https://github.com/xiangnan0811/houfeng/compare/v0.49.1...v0.50.0) (2026-06-08)


### Features

* add archive asset visibility controls ([4844752](https://github.com/xiangnan0811/houfeng/commit/4844752c08e5fc9dc8c0fcb4646690eab90d0719))
* add archive asset visibility controls ([106a59c](https://github.com/xiangnan0811/houfeng/commit/106a59c2e046a7fe53307ac9b28c1f43961f8ae0))

## [0.49.1](https://github.com/xiangnan0811/houfeng/compare/v0.49.0...v0.49.1) (2026-06-07)


### Bug Fixes

* unify interaction confirmation modals ([017cf9b](https://github.com/xiangnan0811/houfeng/commit/017cf9b8e5fd5d040a848ac332dadc57eac9e1c0))

## [0.49.0](https://github.com/xiangnan0811/houfeng/compare/v0.48.0...v0.49.0) (2026-06-06)


### Features

* add asset decision comparison insight ([#229](https://github.com/xiangnan0811/houfeng/issues/229)) ([2fb40e0](https://github.com/xiangnan0811/houfeng/commit/2fb40e0214882eae149f9618cdeb96b02006905e))

## [0.48.0](https://github.com/xiangnan0811/houfeng/compare/v0.47.0...v0.48.0) (2026-06-06)


### Features

* **web:** guide asset decision scenario progression ([df8d340](https://github.com/xiangnan0811/houfeng/commit/df8d340e68363647e2d048d7a4b707deca5f3be1))
* **web:** guide asset decision scenario progression ([619e642](https://github.com/xiangnan0811/houfeng/commit/619e642add13be6448273b4d5c4877193e07a5d4))

## [0.47.0](https://github.com/xiangnan0811/houfeng/compare/v0.46.0...v0.47.0) (2026-06-06)


### Features

* **web:** polish asset decisions workbench ([08f417e](https://github.com/xiangnan0811/houfeng/commit/08f417e74e83c448c40f531b2a1199e5e06282d9))

## [0.46.0](https://github.com/xiangnan0811/houfeng/compare/v0.45.0...v0.46.0) (2026-06-06)


### Features

* **web:** polish asset decision integration links ([cb41a9f](https://github.com/xiangnan0811/houfeng/commit/cb41a9fe20df214a349dd1dc19e9fdc51b29cfd3))
* **web:** polish asset decision integration links ([f8a3cfc](https://github.com/xiangnan0811/houfeng/commit/f8a3cfc543ee28d30a94658e3f803de64fdeccf3))


### Documentation

* **trellis:** add asset decisions integration polish task ([f13f066](https://github.com/xiangnan0811/houfeng/commit/f13f066fa8ade0c1f5e5abd443958a851841da45))

## [0.45.0](https://github.com/xiangnan0811/houfeng/compare/v0.44.2...v0.45.0) (2026-06-06)


### Features

* **web:** refine asset decisions workbench UX ([b7614ec](https://github.com/xiangnan0811/houfeng/commit/b7614ec7a4cad73397b8d3c7bd3944c78cde1e78))
* **web:** refine asset decisions workbench UX ([8e81e0e](https://github.com/xiangnan0811/houfeng/commit/8e81e0e9bc4ee5273fc7dccf2c30097cc0aa6742))


### Documentation

* **trellis:** add asset decisions workbench UX task ([0e9b43e](https://github.com/xiangnan0811/houfeng/commit/0e9b43e6b0efcba4aa38313cd74742a3499fe72a))

## [0.44.2](https://github.com/xiangnan0811/houfeng/compare/v0.44.1...v0.44.2) (2026-06-06)


### Bug Fixes

* **store:** upsert active incidents ([5773e03](https://github.com/xiangnan0811/houfeng/commit/5773e037d63017127cb7747036afb13c8c6c0410))

## [0.44.1](https://github.com/xiangnan0811/houfeng/compare/v0.44.0...v0.44.1) (2026-06-06)


### Bug Fixes

* **db:** recreate asset decision records view during followup migration ([a1b3312](https://github.com/xiangnan0811/houfeng/commit/a1b331297812bf4d1ccc29eb34594953894f51d4))

## [0.44.0](https://github.com/xiangnan0811/houfeng/compare/v0.43.0...v0.44.0) (2026-06-06)


### Features

* **asset-decisions:** add execution orchestration plans ([c1b6773](https://github.com/xiangnan0811/houfeng/commit/c1b677344a53f86f6e4259c21dc92a32765a70f9))

## [0.43.0](https://github.com/xiangnan0811/houfeng/compare/v0.42.0...v0.43.0) (2026-06-06)


### Features

* **web:** add asset decision closed-loop guide ([5c42049](https://github.com/xiangnan0811/houfeng/commit/5c4204963dbde90276eca0767c2f022651769ef6))

## [0.42.0](https://github.com/xiangnan0811/houfeng/compare/v0.41.0...v0.42.0) (2026-06-06)


### Features

* enhance asset decision scenario workbench ([861099f](https://github.com/xiangnan0811/houfeng/commit/861099fd4b66880796ee98f5eee2057e5cba15f9))
* enhance asset decision scenario workbench ([c9372d2](https://github.com/xiangnan0811/houfeng/commit/c9372d2946aa0c75b8be5bd885b443a26e836eca))

## [0.41.0](https://github.com/xiangnan0811/houfeng/compare/v0.40.0...v0.41.0) (2026-06-05)


### Features

* **asset-decisions:** add scenario workbench ([7a2c4c3](https://github.com/xiangnan0811/houfeng/commit/7a2c4c3151b41460882f54d17ac781b0e5d54882))
* **asset-decisions:** add scenario workbench ([956cfba](https://github.com/xiangnan0811/houfeng/commit/956cfba106090f4a1fc8b00bf80767acdc929bec))

## [0.40.0](https://github.com/xiangnan0811/houfeng/compare/v0.39.0...v0.40.0) (2026-06-05)


### Features

* **asset-decisions:** add execution readback ([07cbf10](https://github.com/xiangnan0811/houfeng/commit/07cbf1042a6ef79571ba7f9158082bdd3017d140))

## [0.39.0](https://github.com/xiangnan0811/houfeng/compare/v0.38.0...v0.39.0) (2026-06-05)


### Features

* **asset-decisions:** track decision follow-ups ([4885fcc](https://github.com/xiangnan0811/houfeng/commit/4885fccead5ae9ffbe17272c4892227422f67e7a))
* **asset-decisions:** track decision follow-ups ([0190e7c](https://github.com/xiangnan0811/houfeng/commit/0190e7cc17a1dbc0ea7a56250d14450a199c9303))

## [0.38.0](https://github.com/xiangnan0811/houfeng/compare/v0.37.0...v0.38.0) (2026-06-05)


### Features

* **asset-decisions:** add evidence assessment ([a7b7962](https://github.com/xiangnan0811/houfeng/commit/a7b79620a86a5db6e022cc14c8623ed2820df00a))
* **asset-decisions:** add evidence assessment ([a7b7962](https://github.com/xiangnan0811/houfeng/commit/a7b79620a86a5db6e022cc14c8623ed2820df00a))
* **asset-decisions:** add evidence assessment ([938f129](https://github.com/xiangnan0811/houfeng/commit/938f129e9aa97bd1650f0f36925e1d418c4ac389))

## [0.37.0](https://github.com/xiangnan0811/houfeng/compare/v0.36.0...v0.37.0) (2026-06-05)


### Features

* **asset-decisions:** persist portfolio decision records ([f595b1a](https://github.com/xiangnan0811/houfeng/commit/f595b1a6a335ed5bb8432bdf9818ba33a8ee1795))

## [0.36.0](https://github.com/xiangnan0811/houfeng/compare/v0.35.0...v0.36.0) (2026-06-05)


### Features

* **asset-decisions:** add portfolio decision workbench ([2bb3d16](https://github.com/xiangnan0811/houfeng/commit/2bb3d16e4e08218b62f5085477dc61fa78a79177))

## [0.35.0](https://github.com/xiangnan0811/houfeng/compare/v0.34.0...v0.35.0) (2026-06-04)


### Features

* **providers:** polish provider directory table ([#197](https://github.com/xiangnan0811/houfeng/issues/197)) ([be5a131](https://github.com/xiangnan0811/houfeng/commit/be5a131e7f45d754c6f9d5a3e9e86c8cbed68373))

## [0.34.0](https://github.com/xiangnan0811/houfeng/compare/v0.33.0...v0.34.0) (2026-06-04)


### Features

* **providers:** add provider directory context ([1f218f1](https://github.com/xiangnan0811/houfeng/commit/1f218f1f7eb5dcc50e9e52129b86ee47f9d91738))

## [0.33.0](https://github.com/xiangnan0811/houfeng/compare/v0.32.0...v0.33.0) (2026-06-03)


### Features

* **subscriptions:** polish cost insights UX ([#193](https://github.com/xiangnan0811/houfeng/issues/193)) ([872aa7b](https://github.com/xiangnan0811/houfeng/commit/872aa7b62c442430f6d33ef65cc66436270e5d09))

## [0.32.0](https://github.com/xiangnan0811/houfeng/compare/v0.31.0...v0.32.0) (2026-06-03)


### Features

* refine subscription cost workbench ([a840a31](https://github.com/xiangnan0811/houfeng/commit/a840a31794b617326d8835d4ac4ece5b36d896bb))

## [0.31.0](https://github.com/xiangnan0811/houfeng/compare/v0.30.1...v0.31.0) (2026-06-03)


### Features

* **subscriptions:** rebuild cost workbench ([1fc2404](https://github.com/xiangnan0811/houfeng/commit/1fc240413dcec93c3a909c0ba1977383a6583138))

## [0.30.1](https://github.com/xiangnan0811/houfeng/compare/v0.30.0...v0.30.1) (2026-06-02)


### Bug Fixes

* **web:** show shared metric hover values inline ([787b8ed](https://github.com/xiangnan0811/houfeng/commit/787b8ed25aacc1674fb6d383dded76947c5c7217))

## [0.30.0](https://github.com/xiangnan0811/houfeng/compare/v0.29.0...v0.30.0) (2026-06-02)


### Features

* **monitoring:** improve realtime detail watchtower ([88e729c](https://github.com/xiangnan0811/houfeng/commit/88e729c92a6de6f5f03a24116c6aed128aedb172))

## [0.29.0](https://github.com/xiangnan0811/houfeng/compare/v0.28.0...v0.29.0) (2026-06-02)


### Features

* **subscriptions:** add VPS cost center ([cd5a68a](https://github.com/xiangnan0811/houfeng/commit/cd5a68a79e42322b4f6489cf97320dacef0afce1))

## [0.28.0](https://github.com/xiangnan0811/houfeng/compare/v0.27.0...v0.28.0) (2026-06-02)


### Features

* **monitoring:** restore history windows and realtime metrics ([792f2dd](https://github.com/xiangnan0811/houfeng/commit/792f2ddfadfadb332564c96bc62899c5bfe4e54d))

## [0.27.0](https://github.com/xiangnan0811/houfeng/compare/v0.26.1...v0.27.0) (2026-06-02)


### Features

* **vps:** streamline VPS asset UX flows ([#179](https://github.com/xiangnan0811/houfeng/issues/179)) ([dd99d99](https://github.com/xiangnan0811/houfeng/commit/dd99d99b94b9324a6152ab12edc41a26e3aac485))

## [0.26.1](https://github.com/xiangnan0811/houfeng/compare/v0.26.0...v0.26.1) (2026-06-01)


### Bug Fixes

* **auth:** preserve upgrade login diagnostics ([de224c3](https://github.com/xiangnan0811/houfeng/commit/de224c3c31fdf72028af7d487f426ae4f67fb935))

## [0.26.0](https://github.com/xiangnan0811/houfeng/compare/v0.25.1...v0.26.0) (2026-06-01)


### Features

* make VPS the control plane root ([59b56d0](https://github.com/xiangnan0811/houfeng/commit/59b56d05e6a23d0f854326cbdff4f3e2e67144a8))

## [0.25.1](https://github.com/xiangnan0811/houfeng/compare/v0.25.0...v0.25.1) (2026-06-01)


### Bug Fixes

* **agent:** support legacy sync state upgrade ([8b78a93](https://github.com/xiangnan0811/houfeng/commit/8b78a939a3f6823648976bb21891ce8f574e4df2))

## [0.25.0](https://github.com/xiangnan0811/houfeng/compare/v0.24.1...v0.25.0) (2026-06-01)


### Features

* rename nodes to monitoring instances ([0236fee](https://github.com/xiangnan0811/houfeng/commit/0236feee73fefe98b54c06b002ba1b9f6569e2a7))

## [0.24.1](https://github.com/xiangnan0811/houfeng/compare/v0.24.0...v0.24.1) (2026-05-31)


### CI

* use node24 artifact actions ([3252b8f](https://github.com/xiangnan0811/houfeng/commit/3252b8f14aa034eca223f2e771f835d174c479b1))

## [0.24.0](https://github.com/xiangnan0811/houfeng/compare/v0.23.0...v0.24.0) (2026-05-31)


### Features

* coordinate asset lifecycle cancellation ([5d6539c](https://github.com/xiangnan0811/houfeng/commit/5d6539cb16d5d1d11c79e21f1a182c06e0213377))

## [0.23.0](https://github.com/xiangnan0811/houfeng/compare/v0.22.0...v0.23.0) (2026-05-30)


### Features

* **web:** detail-page IA — decision boards, drawer→modal sweep ([#162](https://github.com/xiangnan0811/houfeng/issues/162)) ([fd1d8a3](https://github.com/xiangnan0811/houfeng/commit/fd1d8a3e4180bba6672a074172fd399421d19f2d))

## [0.22.0](https://github.com/xiangnan0811/houfeng/compare/v0.21.0...v0.22.0) (2026-05-29)


### Features

* **web:** convert VPS create flow to centered modal with Select atom ([8145cc7](https://github.com/xiangnan0811/houfeng/commit/8145cc7f6c9b0fc5a1b4d919836e6ea71919d291))
* **web:** VPS 创建流程 Drawer→Modal + 全局 select caret 统一 ([4617439](https://github.com/xiangnan0811/houfeng/commit/4617439d7bccb090abb7735add6354320fe1c4d2))

## [0.21.0](https://github.com/xiangnan0811/houfeng/compare/v0.20.0...v0.21.0) (2026-05-29)


### Features

* **web:** complete page IA migration and events page refactoring ([b37413c](https://github.com/xiangnan0811/houfeng/commit/b37413c3d4341006f95cdac89cc3f6fa02fed51d))
* **web:** migrate to pure CSS design system with 3-theme token layer ([eaae2a6](https://github.com/xiangnan0811/houfeng/commit/eaae2a67e58ddf8a7ceff5228212996ae5f6a629))
* **web:** page IA migration and events page refactoring ([d281656](https://github.com/xiangnan0811/houfeng/commit/d281656ae9a57b8bd625ec50706e13d346734eaa))


### Bug Fixes

* **web:** consolidate design system into single index.css and complete TopBar ([6d74540](https://github.com/xiangnan0811/houfeng/commit/6d74540075e53f5855742166d4f2f8433743a868))

## [0.20.0](https://github.com/xiangnan0811/houfeng/compare/v0.19.0...v0.20.0) (2026-05-22)


### Features

* compress frontend workflow hierarchy ([954e82c](https://github.com/xiangnan0811/houfeng/commit/954e82cc6fe4385db2a50dbdf8173aa879a98a49))
* refine frontend workflow information architecture ([4ff1e02](https://github.com/xiangnan0811/houfeng/commit/4ff1e0205b838f94739ed21acf96d83762303f3c))

## [0.19.0](https://github.com/xiangnan0811/houfeng/compare/v0.18.0...v0.19.0) (2026-05-22)


### Features

* refine Houfeng workbench visual system ([6d77cef](https://github.com/xiangnan0811/houfeng/commit/6d77cef1e5243b4a9ab89080485e1af002866bb8))

## [0.18.0](https://github.com/xiangnan0811/houfeng/compare/v0.17.0...v0.18.0) (2026-05-21)


### Features

* refine login page auth boundary copy ([#152](https://github.com/xiangnan0811/houfeng/issues/152)) ([de7e1b0](https://github.com/xiangnan0811/houfeng/commit/de7e1b071be9e6c0baf4c1c361a06090ac76d73d))

## [0.17.0](https://github.com/xiangnan0811/houfeng/compare/v0.16.0...v0.17.0) (2026-05-21)


### Features

* optimize subscription evidence information architecture ([14f5d5d](https://github.com/xiangnan0811/houfeng/commit/14f5d5d4e5a35eb388a23da012ab750c1add0ec2))

## [0.16.0](https://github.com/xiangnan0811/houfeng/compare/v0.15.0...v0.16.0) (2026-05-21)


### Features

* optimize settings page information architecture ([fa328bd](https://github.com/xiangnan0811/houfeng/commit/fa328bda1eeb300267631dcd48c318fc9cc66242))

## [0.15.0](https://github.com/xiangnan0811/houfeng/compare/v0.14.0...v0.15.0) (2026-05-21)


### Features

* optimize asset decision queue information architecture ([2899795](https://github.com/xiangnan0811/houfeng/commit/28997952b70948a73b398d64685fff42ec135ad1))

## [0.14.0](https://github.com/xiangnan0811/houfeng/compare/v0.13.0...v0.14.0) (2026-05-21)


### Features

* optimize asset support page information architecture ([9a51187](https://github.com/xiangnan0811/houfeng/commit/9a511874ff40051fa19b69403f52e7049f6a29e3))

## [0.13.0](https://github.com/xiangnan0811/houfeng/compare/v0.12.0...v0.13.0) (2026-05-20)


### Features

* optimize target detail information architecture ([#140](https://github.com/xiangnan0811/houfeng/issues/140)) ([a74c439](https://github.com/xiangnan0811/houfeng/commit/a74c439600cc8afba7c6fe229eca1dfa927f5264))

## [0.12.0](https://github.com/xiangnan0811/houfeng/compare/v0.11.0...v0.12.0) (2026-05-20)


### Features

* optimize node onboarding information architecture ([#138](https://github.com/xiangnan0811/houfeng/issues/138)) ([b1dee12](https://github.com/xiangnan0811/houfeng/commit/b1dee1283c49fde80f41e55101f7c88f70b5bbaf))

## [0.11.0](https://github.com/xiangnan0811/houfeng/compare/v0.10.0...v0.11.0) (2026-05-20)


### Features

* trigger vps page ia release ([#136](https://github.com/xiangnan0811/houfeng/issues/136)) ([01c60a7](https://github.com/xiangnan0811/houfeng/commit/01c60a75bb92d5772889a2e4dfa805e5dc37c4f5))

## [0.10.0](https://github.com/xiangnan0811/houfeng/compare/v0.9.0...v0.10.0) (2026-05-20)


### Features

* optimize settings page information architecture ([aa6cd52](https://github.com/xiangnan0811/houfeng/commit/aa6cd526d7f3b14f238a4afff19444e724e74845))

## [0.9.0](https://github.com/xiangnan0811/houfeng/compare/v0.8.0...v0.9.0) (2026-05-20)


### Features

* optimize node compare information architecture ([791b487](https://github.com/xiangnan0811/houfeng/commit/791b4871140755fcdb8644b1e230ad37b1896499))

## [0.8.0](https://github.com/xiangnan0811/houfeng/compare/v0.7.0...v0.8.0) (2026-05-20)


### Features

* align observability list controls ([5ebe113](https://github.com/xiangnan0811/houfeng/commit/5ebe1134ca2fc44fc157d3e6ea328f88799d3aca))

## [0.7.0](https://github.com/xiangnan0811/houfeng/compare/v0.6.0...v0.7.0) (2026-05-20)


### Features

* optimize target detail information architecture ([7479685](https://github.com/xiangnan0811/houfeng/commit/7479685d4d523761f08c195f2c6aebf2776be9f8))

## [0.6.0](https://github.com/xiangnan0811/houfeng/compare/v0.5.0...v0.6.0) (2026-05-19)


### Features

* restore asset ledger ia release trigger ([#125](https://github.com/xiangnan0811/houfeng/issues/125)) ([a91f62c](https://github.com/xiangnan0811/houfeng/commit/a91f62c368a6db1bbae8bd9f3968276e86559fce))

## [0.5.0](https://github.com/xiangnan0811/houfeng/compare/v0.4.3...v0.5.0) (2026-05-19)


### Features

* optimize vps detail information architecture ([1b2260b](https://github.com/xiangnan0811/houfeng/commit/1b2260bc82f82a9d29faf27b6b55ac856383ebfd))
* optimize vps detail information architecture ([beedfe2](https://github.com/xiangnan0811/houfeng/commit/beedfe2d25379aab73197ddabe8835a90972e9a7))

## [0.4.3](https://github.com/xiangnan0811/houfeng/compare/v0.4.2...v0.4.3) (2026-05-18)


### Bug Fixes

* connect asset renewal and linkage flows ([9273667](https://github.com/xiangnan0811/houfeng/commit/9273667b11d931004f01a54dd20a60bbc61284dc))

## [0.4.2](https://github.com/xiangnan0811/houfeng/compare/v0.4.1...v0.4.2) (2026-05-18)


### Bug Fixes

* show seconds in chart tooltips ([#116](https://github.com/xiangnan0811/houfeng/issues/116)) ([bd06540](https://github.com/xiangnan0811/houfeng/commit/bd06540ccb6bf3f39543894f0a14191ebe569b85))

## [0.4.1](https://github.com/xiangnan0811/houfeng/compare/v0.4.0...v0.4.1) (2026-05-18)


### Bug Fixes

* document installer restart verification ([#114](https://github.com/xiangnan0811/houfeng/issues/114)) ([d962113](https://github.com/xiangnan0811/houfeng/commit/d962113542345965b1b49dcd0373fe8809787f75))

## [0.4.0](https://github.com/xiangnan0811/houfeng/compare/v0.3.6...v0.4.0) (2026-05-18)


### Features

* add asset current-state edit workflows ([5210d33](https://github.com/xiangnan0811/houfeng/commit/5210d33943e63e67ee181b59a67542dad453e83b))
* add asset history snapshots ([#13](https://github.com/xiangnan0811/houfeng/issues/13)) ([ee60865](https://github.com/xiangnan0811/houfeng/commit/ee60865b43c36d24b03f603065225c604d63c95a))
* add asset ledger frontend pages ([d30bda7](https://github.com/xiangnan0811/houfeng/commit/d30bda7edaceca658e1390d33d85721722952c3f))
* add asset ledger providers api ([#4](https://github.com/xiangnan0811/houfeng/issues/4)) ([7bfc7c2](https://github.com/xiangnan0811/houfeng/commit/7bfc7c278648a04c12d2fcde64fe55792248a71b))
* add asset renewal decision workbench ([#17](https://github.com/xiangnan0811/houfeng/issues/17)) ([ade57fd](https://github.com/xiangnan0811/houfeng/commit/ade57fda3db100564fee52ce7efb7b408cbf2d68))
* add auto-refresh, node comparison, and configurable thresholds (P2) ([bee3622](https://github.com/xiangnan0811/houfeng/commit/bee3622f8f02441479edc05fce62156dd27ee2dc))
* add dashboard asset summary ([#11](https://github.com/xiangnan0811/houfeng/issues/11)) ([1855bf1](https://github.com/xiangnan0811/houfeng/commit/1855bf1e5db4cde0e8d8b05525338b2e9c482946))
* add dashboard filtered deep links ([5974118](https://github.com/xiangnan0811/houfeng/commit/5974118bf401b10f33ddbfe6e8b268ecbb990881))
* add list URL state deep links ([012569d](https://github.com/xiangnan0811/houfeng/commit/012569d55773dada439bdc4036c7b2becee6455e))
* add renewal decision history ([#12](https://github.com/xiangnan0811/houfeng/issues/12)) ([9ebdfd9](https://github.com/xiangnan0811/houfeng/commit/9ebdfd92dc3c73abf19a202e35022d93855755cb))
* add subscriptions backend api ([#7](https://github.com/xiangnan0811/houfeng/issues/7)) ([20f08ed](https://github.com/xiangnan0811/houfeng/commit/20f08ed02f7af92915ecf5e7046ba8fc96fe0e7c))
* add VPS asset archive workflow ([dcba7b2](https://github.com/xiangnan0811/houfeng/commit/dcba7b290c21d771bb50f4982a446eb84ad0648b))
* add vps assets backend api ([#5](https://github.com/xiangnan0811/houfeng/issues/5)) ([de9bd5a](https://github.com/xiangnan0811/houfeng/commit/de9bd5ac2ce3bb54f2d0781c6111c87cac05e276))
* add VPS domain assets MVP ([5a122aa](https://github.com/xiangnan0811/houfeng/commit/5a122aaf37518696285f5d10b6b78651760c3287))
* add VPS experience logs ([#19](https://github.com/xiangnan0811/houfeng/issues/19)) ([8432994](https://github.com/xiangnan0811/houfeng/commit/84329944cc544674e10b223901504a224b2c5292))
* add vps json import dry-run ([#8](https://github.com/xiangnan0811/houfeng/issues/8)) ([946ecb8](https://github.com/xiangnan0811/houfeng/commit/946ecb876136bb51e9453ad70d787d2f8488df13))
* add vps node link backend ([9913a1c](https://github.com/xiangnan0811/houfeng/commit/9913a1c4d55e5db422f626be9814b42a98ec956c))
* add VPS service assets ([#20](https://github.com/xiangnan0811/houfeng/issues/20)) ([20102b1](https://github.com/xiangnan0811/houfeng/commit/20102b11cc76be9b35c62530fc6bb34aad7fcb4b))
* **agent,center,web:** docker container sampling & display ([5a58769](https://github.com/xiangnan0811/houfeng/commit/5a5876993096067c4c7fbdfbcc36b05ad4809b50))
* **agent,center,web:** remote command execution — sync-based + whitelist ([de2a718](https://github.com/xiangnan0811/houfeng/commit/de2a7189493d4f864ce4a37169b453dee787e3e0))
* **center,web:** add feishu webhook notification channel ([7ed5700](https://github.com/xiangnan0811/houfeng/commit/7ed5700523a4e46c2b1bae1a01295a1ec7a623e0))
* **center,web:** batch node operations — select-all + action bar ([554cbfd](https://github.com/xiangnan0811/houfeng/commit/554cbfdfe6978e7043f15f6a098c3e5182a86c1c))
* **center,web:** configurable metric thresholds — replace hardcoded evaluator values ([3d0fb20](https://github.com/xiangnan0811/houfeng/commit/3d0fb20cdb8f346589dac4e82802ffba96f46a1b))
* close asset operation frontend loop ([#15](https://github.com/xiangnan0811/houfeng/issues/15)) ([7b89d44](https://github.com/xiangnan0811/houfeng/commit/7b89d443edddfd3daf6eec432f760b58d5089fc7))
* converge dashboard information architecture ([0ba86c0](https://github.com/xiangnan0811/houfeng/commit/0ba86c0d11638a08156f9f9a6e3c71f1c838f84e))
* dashboard 24h incident trend sparklines ([067b3af](https://github.com/xiangnan0811/houfeng/commit/067b3af688cc919ded45a3cdcdec28bf2bf4cfe2))
* enrich dashboard operating context ([0091a3c](https://github.com/xiangnan0811/houfeng/commit/0091a3c611b0ba454144a80b5014bd08b306ee32))
* extend dashboard contract ([4842bb6](https://github.com/xiangnan0811/houfeng/commit/4842bb6ba9dcc3520b6661f3bd44714ff3283456))
* make shell status counts credible ([2956978](https://github.com/xiangnan0811/houfeng/commit/29569780e3894c6b20f3c01ceb2dbc2a535a5827))
* mark center logging release ([56808cd](https://github.com/xiangnan0811/houfeng/commit/56808cdd19f60decafd603f8fd1361a124ceb930))
* polish dashboard visual efficiency ([6401515](https://github.com/xiangnan0811/houfeng/commit/64015159ded9ca5c41cd0c87ce4803c93cf73e92))
* polish dashboard visual focus ([570a72b](https://github.com/xiangnan0811/houfeng/commit/570a72b36bd50d4c14718d3d4e58d33d93e9a673))
* polish dashboard, nodes list, and node detail pages (P0) ([d5280a8](https://github.com/xiangnan0811/houfeng/commit/d5280a82de20bf08cdbb1eae674e6031c9081699))
* polish dashboard, nodes, and node detail pages (P1) ([df7d0f5](https://github.com/xiangnan0811/houfeng/commit/df7d0f5c1d0471398c5c302fc8653d63009bc237))
* redesign dashboard workbench ([3dedbd1](https://github.com/xiangnan0811/houfeng/commit/3dedbd1f14ae1dc73843cb3975dd275de91b52b2))
* refine dashboard system overview ([2070255](https://github.com/xiangnan0811/houfeng/commit/2070255d79283748b12b8864945274109305b7b9))
* show vps timeline history ([#14](https://github.com/xiangnan0811/houfeng/issues/14)) ([562b4b1](https://github.com/xiangnan0811/houfeng/commit/562b4b141f324f99a49389884a121abcc9a75748))
* simplify dashboard decision flow ([0db7658](https://github.com/xiangnan0811/houfeng/commit/0db7658ce12ef932601b42fc369eb9a56bd2e176))
* unify web UI surfaces across core pages ([2d92661](https://github.com/xiangnan0811/houfeng/commit/2d9266125345d3b894358b8547e9a0d2f46895f5))
* **web,center:** add group field to nodes & targets ([321aef9](https://github.com/xiangnan0811/houfeng/commit/321aef9bdf208402baa4f807c95e49a932b6c324))
* **web,center:** add node sparklines to list — 3-metric trend strip ([78fbfb4](https://github.com/xiangnan0811/houfeng/commit/78fbfb4b4511c1380a47c9d30090aad3d3542a41))
* **web,center:** targets watchtower — compact header, danger zone, latency sparklines ([65500b5](https://github.com/xiangnan0811/houfeng/commit/65500b53f62539ca748935b045c525d326f8e82a))
* **web,center:** time window selector (24h/7d/30d) on detail pages ([2665cdf](https://github.com/xiangnan0811/houfeng/commit/2665cdf1062f51946701279d0144f313f3cf0b71))
* **web:** align dashboard abnormal-node rows with watchtower ([cf7d45b](https://github.com/xiangnan0811/houfeng/commit/cf7d45bd882af168aa7629d18a42b3979d20aedf))
* **web:** align dashboard target rows with watchtower ([4ed7407](https://github.com/xiangnan0811/houfeng/commit/4ed7407a56164ee87edc78ec9927d5b768267252))
* **web:** align dashboard with v2 — DataTable migration + Hostname ([5a85db5](https://github.com/xiangnan0811/houfeng/commit/5a85db55a0d955bc193e6f14fad7922a5b48a577))
* **web:** apply FilterBar to NodesPage with §6.3 7 filters ([43af18b](https://github.com/xiangnan0811/houfeng/commit/43af18b832ca7f4d86e1baa2b11f749a3a786364))
* **web:** apply FilterBar to TargetsPage with §6.4 6 filters ([7cbf8d6](https://github.com/xiangnan0811/houfeng/commit/7cbf8d66cfb44a75d02ec67575f0f7d3b2f2bfad))
* **web:** apply v2-houfeng visual language across all pages ([1b5184c](https://github.com/xiangnan0811/houfeng/commit/1b5184c7d3dee4e5fb4e2a1024630a587f3831ad))
* **web:** EventsPage 4 missing features (backfill toggle / time segmented / grouping / load-more) ([e8c6908](https://github.com/xiangnan0811/houfeng/commit/e8c69085c5788f31d8fac58f5163c136fcd18bb4))
* **web:** polish settings page — compact grid, json preview, retention units ([32b6418](https://github.com/xiangnan0811/houfeng/commit/32b64180f474b5c027aad24b53b77d82d57411ce))
* **web:** redesign node detail as ops-first watchtower view ([67cd668](https://github.com/xiangnan0811/houfeng/commit/67cd668cda6d88d4bf4597c259df6759d63f93e3))
* **web:** redesign node list & detail pages — DataTable + interactive sparklines ([a8da262](https://github.com/xiangnan0811/houfeng/commit/a8da2626067a5b6cca80000d0785fed924755880))
* **web:** redesign node onboarding — Stepper, token UX, install template ([db37320](https://github.com/xiangnan0811/houfeng/commit/db373205b6b79e90c101a1b27089df20c13173cf))
* **web:** redesign target list & detail — DataTable + sparkline + observation table ([bba86ff](https://github.com/xiangnan0811/houfeng/commit/bba86ff5d74e193b756e3e318367ccc43af8c219))
* **web:** shared FilterBar component family ([05cb274](https://github.com/xiangnan0811/houfeng/commit/05cb2744f185fee349324eadfa4b7372cfb0386f))
* **web:** top bar with breadcrumb and global search ([57eab32](https://github.com/xiangnan0811/houfeng/commit/57eab32c8c1a967a264479af2256ce25d35d68c1))
* **web:** wire Sparkline into NodeDetailPage trend cards ([871f31f](https://github.com/xiangnan0811/houfeng/commit/871f31f8a4ba25cad5e3fe8c212af600a2cb835b))
* **web:** wrap mono on events / settings pages — closes gap [#20](https://github.com/xiangnan0811/houfeng/issues/20) ([24fd997](https://github.com/xiangnan0811/houfeng/commit/24fd997863f40b86b4285c56a84738f078d75491))


### Bug Fixes

* **agent/syncqueue:** make fsync optional so runtime tests pass on slow filesystems ([8efe172](https://github.com/xiangnan0811/houfeng/commit/8efe172566e9529cf21913a0bf20765f1bc8752b))
* build static agent release assets ([a585250](https://github.com/xiangnan0811/houfeng/commit/a5852508ad5274d1281669378a8ee6d118248869))
* **ci:** allow GitHub Actions jobs to start ([ba4846e](https://github.com/xiangnan0811/houfeng/commit/ba4846ebfba59878833bcdc3d94022f6dcc94303))
* close audit blockers ([27eb325](https://github.com/xiangnan0811/houfeng/commit/27eb325cd06cabac162951920216267b37316147))
* **db:** normalize sessions index names to idx_&lt;table&gt;_&lt;purpose&gt; (gap [#4](https://github.com/xiangnan0811/houfeng/issues/4)) ([8cbae4d](https://github.com/xiangnan0811/houfeng/commit/8cbae4d4113b1e8701d1a7d41c524997293208bc))
* keep agent release assets clean ([ee65bf9](https://github.com/xiangnan0811/houfeng/commit/ee65bf993de6a0f263d0d053c4ee45cd7e187684))
* mark agent asset publishing release ([d5a85a7](https://github.com/xiangnan0811/houfeng/commit/d5a85a73c707795f718fd51834af9de847f880f5))
* mark UI theme hardening release ([#99](https://github.com/xiangnan0811/houfeng/issues/99)) ([3ab2dfb](https://github.com/xiangnan0811/houfeng/commit/3ab2dfbdfcdb6758e8561ab5330ba48d0d3dedc9))
* settle linked VPS loading ([b0759a3](https://github.com/xiangnan0811/houfeng/commit/b0759a3a265e409cf60a722bf618009a33a1d1c6))
* stabilize runtime action sync tests ([#6](https://github.com/xiangnan0811/houfeng/issues/6)) ([ed7d5f1](https://github.com/xiangnan0811/houfeng/commit/ed7d5f174710fc746e00a03eb3730f37beff69fb))
* support macOS host sampling ([b1edb66](https://github.com/xiangnan0811/houfeng/commit/b1edb665deacddeed22c1410430ce68176adcbf0))
* tune agent observability cadence ([6b70f07](https://github.com/xiangnan0811/houfeng/commit/6b70f07143db0dd9c801f6da2d76bb45081226d1))
* **web:** clean up watchtower — remove duplicate sections, sticky header, duration ([87ea954](https://github.com/xiangnan0811/houfeng/commit/87ea954177c4e2c4e3d44615c12dfb71b578d0ca))
* **web:** clear lint baseline (4 errors) ([75d4034](https://github.com/xiangnan0811/houfeng/commit/75d403438e168c8cc1e5847796309d7e2c52a7e4))


### Documentation

* advance UI roadmap to UX-7D ([#71](https://github.com/xiangnan0811/houfeng/issues/71)) ([8b77eba](https://github.com/xiangnan0811/houfeng/commit/8b77eba9da1413a0138ab8debd3f7b07f5a862fa))
* align audit truth surfaces ([69e8c56](https://github.com/xiangnan0811/houfeng/commit/69e8c56e81f42f2b6836e61ea5817d4fcc68e5af))
* clarify gap [#3](https://github.com/xiangnan0811/houfeng/issues/3) (migration 0004 collision) cannot be renamed safely ([6a52ced](https://github.com/xiangnan0811/houfeng/commit/6a52ceddb9f1de9566b36ac400a1bcce7ed31fd8))
* **design:** supersede v1.x with v2-houfeng design language ([e049d2f](https://github.com/xiangnan0811/houfeng/commit/e049d2fdaa3f751241612d2246340fbdd93fd184))
* document dashboard deep link contracts ([c8aa7d9](https://github.com/xiangnan0811/houfeng/commit/c8aa7d94c7f2897ba64f53088d096e6550ae2932))
* draft next-phase plan and align project entry docs with V1 收口 reality ([d23071f](https://github.com/xiangnan0811/houfeng/commit/d23071f55b9f6b483341d860039093e956f679d5))
* **operations:** record 2026-05-02 live PostgreSQL smoke run ([6394b29](https://github.com/xiangnan0811/houfeng/commit/6394b29232aed3d8365094c9ca25d70882451fcb))
* record Asset Ledger roadmap completion ([8724ddc](https://github.com/xiangnan0811/houfeng/commit/8724ddcb402f6d9925478621360f521d673a6c66))
* refine asset ledger development plan ([#3](https://github.com/xiangnan0811/houfeng/issues/3)) ([8575084](https://github.com/xiangnan0811/houfeng/commit/8575084c59af9f8ffa7ff055bc62903520da6e89))
* **release:** reassess gap-checklist Closed batch 1 (Product/arch + Core model) ([dfa32fc](https://github.com/xiangnan0811/houfeng/commit/dfa32fc26e53b8e3f6874d2109ee595dcd0d3cf2))
* **release:** reassess gap-checklist Closed batch 2 (Runtime + Notifications) ([3f7cca9](https://github.com/xiangnan0811/houfeng/commit/3f7cca9aff4406624bfb6f93a9a3464e64b66bbb))
* **release:** reassess gap-checklist Closed batch 3 (UI surfaces) ([f09bdf7](https://github.com/xiangnan0811/houfeng/commit/f09bdf722683ae433a6fab8b4b88c1e42ebb54f6))
* **release:** reassess gap-checklist Closed batch 4 (Delivery + Auth + V1.x visual) ([227537d](https://github.com/xiangnan0811/houfeng/commit/227537da2c34cf69d69976b1a73573357a5c4dfc))
* **release:** reframe next-phase-plan and gap-checklist banner with reassess findings ([4cbbed9](https://github.com/xiangnan0811/houfeng/commit/4cbbed9b6220e794551f986c5b2508a9f80c1311))
* **release:** sync next-phase-plan + gap-checklist with Stage 1 完成度 ([f9ecb47](https://github.com/xiangnan0811/houfeng/commit/f9ecb472004ba4cd0efa2dc958dd605c7db75caf))
* sync 4 caveats from 2026-05-02 V1 smoke run ([92e5b6f](https://github.com/xiangnan0811/houfeng/commit/92e5b6fbbe1bc44d7326cfaaaf12807b07af640c))


### Build System

* clean. ([321aef9](https://github.com/xiangnan0811/houfeng/commit/321aef9bdf208402baa4f807c95e49a932b6c324))


### CI

* upgrade GitHub Actions to Node 24 runtime ([39c7b35](https://github.com/xiangnan0811/houfeng/commit/39c7b356532685d76cc5a0af350b10fdf5b497fa))

## [0.3.6](https://github.com/xiangnan0811/houfeng/compare/v0.3.5...v0.3.6) (2026-05-18)


### Bug Fixes

* tune agent observability cadence ([6b70f07](https://github.com/xiangnan0811/houfeng/commit/6b70f07143db0dd9c801f6da2d76bb45081226d1))

## [0.3.5](https://github.com/xiangnan0811/houfeng/compare/v0.3.4...v0.3.5) (2026-05-18)


### Bug Fixes

* settle linked VPS loading ([b0759a3](https://github.com/xiangnan0811/houfeng/commit/b0759a3a265e409cf60a722bf618009a33a1d1c6))

## [0.3.4](https://github.com/xiangnan0811/houfeng/compare/v0.3.3...v0.3.4) (2026-05-17)


### Bug Fixes

* build static agent release assets ([a585250](https://github.com/xiangnan0811/houfeng/commit/a5852508ad5274d1281669378a8ee6d118248869))

## [0.3.3](https://github.com/xiangnan0811/houfeng/compare/v0.3.2...v0.3.3) (2026-05-17)


### Bug Fixes

* keep agent release assets clean ([ee65bf9](https://github.com/xiangnan0811/houfeng/commit/ee65bf993de6a0f263d0d053c4ee45cd7e187684))

## [0.3.2](https://github.com/xiangnan0811/houfeng/compare/v0.3.1...v0.3.2) (2026-05-17)


### Bug Fixes

* mark agent asset publishing release ([d5a85a7](https://github.com/xiangnan0811/houfeng/commit/d5a85a73c707795f718fd51834af9de847f880f5))

## [0.3.1](https://github.com/xiangnan0811/houfeng/compare/v0.3.0...v0.3.1) (2026-05-17)


### Bug Fixes

* mark UI theme hardening release ([#99](https://github.com/xiangnan0811/houfeng/issues/99)) ([3ab2dfb](https://github.com/xiangnan0811/houfeng/commit/3ab2dfbdfcdb6758e8561ab5330ba48d0d3dedc9))

## [0.3.0](https://github.com/xiangnan0811/houfeng/compare/v0.2.0...v0.3.0) (2026-05-17)


### Features

* mark center logging release ([56808cd](https://github.com/xiangnan0811/houfeng/commit/56808cdd19f60decafd603f8fd1361a124ceb930))

## [0.2.0](https://github.com/xiangnan0811/houfeng/compare/v0.1.0...v0.2.0) (2026-05-17)


### Features

* add asset current-state edit workflows ([5210d33](https://github.com/xiangnan0811/houfeng/commit/5210d33943e63e67ee181b59a67542dad453e83b))
* add asset history snapshots ([#13](https://github.com/xiangnan0811/houfeng/issues/13)) ([ee60865](https://github.com/xiangnan0811/houfeng/commit/ee60865b43c36d24b03f603065225c604d63c95a))
* add asset ledger frontend pages ([d30bda7](https://github.com/xiangnan0811/houfeng/commit/d30bda7edaceca658e1390d33d85721722952c3f))
* add asset ledger providers api ([#4](https://github.com/xiangnan0811/houfeng/issues/4)) ([7bfc7c2](https://github.com/xiangnan0811/houfeng/commit/7bfc7c278648a04c12d2fcde64fe55792248a71b))
* add asset renewal decision workbench ([#17](https://github.com/xiangnan0811/houfeng/issues/17)) ([ade57fd](https://github.com/xiangnan0811/houfeng/commit/ade57fda3db100564fee52ce7efb7b408cbf2d68))
* add auto-refresh, node comparison, and configurable thresholds (P2) ([bee3622](https://github.com/xiangnan0811/houfeng/commit/bee3622f8f02441479edc05fce62156dd27ee2dc))
* add dashboard asset summary ([#11](https://github.com/xiangnan0811/houfeng/issues/11)) ([1855bf1](https://github.com/xiangnan0811/houfeng/commit/1855bf1e5db4cde0e8d8b05525338b2e9c482946))
* add dashboard filtered deep links ([5974118](https://github.com/xiangnan0811/houfeng/commit/5974118bf401b10f33ddbfe6e8b268ecbb990881))
* add list URL state deep links ([012569d](https://github.com/xiangnan0811/houfeng/commit/012569d55773dada439bdc4036c7b2becee6455e))
* add renewal decision history ([#12](https://github.com/xiangnan0811/houfeng/issues/12)) ([9ebdfd9](https://github.com/xiangnan0811/houfeng/commit/9ebdfd92dc3c73abf19a202e35022d93855755cb))
* add subscriptions backend api ([#7](https://github.com/xiangnan0811/houfeng/issues/7)) ([20f08ed](https://github.com/xiangnan0811/houfeng/commit/20f08ed02f7af92915ecf5e7046ba8fc96fe0e7c))
* add VPS asset archive workflow ([dcba7b2](https://github.com/xiangnan0811/houfeng/commit/dcba7b290c21d771bb50f4982a446eb84ad0648b))
* add vps assets backend api ([#5](https://github.com/xiangnan0811/houfeng/issues/5)) ([de9bd5a](https://github.com/xiangnan0811/houfeng/commit/de9bd5ac2ce3bb54f2d0781c6111c87cac05e276))
* add VPS domain assets MVP ([5a122aa](https://github.com/xiangnan0811/houfeng/commit/5a122aaf37518696285f5d10b6b78651760c3287))
* add VPS experience logs ([#19](https://github.com/xiangnan0811/houfeng/issues/19)) ([8432994](https://github.com/xiangnan0811/houfeng/commit/84329944cc544674e10b223901504a224b2c5292))
* add vps json import dry-run ([#8](https://github.com/xiangnan0811/houfeng/issues/8)) ([946ecb8](https://github.com/xiangnan0811/houfeng/commit/946ecb876136bb51e9453ad70d787d2f8488df13))
* add vps node link backend ([9913a1c](https://github.com/xiangnan0811/houfeng/commit/9913a1c4d55e5db422f626be9814b42a98ec956c))
* add VPS service assets ([#20](https://github.com/xiangnan0811/houfeng/issues/20)) ([20102b1](https://github.com/xiangnan0811/houfeng/commit/20102b11cc76be9b35c62530fc6bb34aad7fcb4b))
* **agent,center,web:** docker container sampling & display ([5a58769](https://github.com/xiangnan0811/houfeng/commit/5a5876993096067c4c7fbdfbcc36b05ad4809b50))
* **agent,center,web:** remote command execution — sync-based + whitelist ([de2a718](https://github.com/xiangnan0811/houfeng/commit/de2a7189493d4f864ce4a37169b453dee787e3e0))
* **center,web:** add feishu webhook notification channel ([7ed5700](https://github.com/xiangnan0811/houfeng/commit/7ed5700523a4e46c2b1bae1a01295a1ec7a623e0))
* **center,web:** batch node operations — select-all + action bar ([554cbfd](https://github.com/xiangnan0811/houfeng/commit/554cbfdfe6978e7043f15f6a098c3e5182a86c1c))
* **center,web:** configurable metric thresholds — replace hardcoded evaluator values ([3d0fb20](https://github.com/xiangnan0811/houfeng/commit/3d0fb20cdb8f346589dac4e82802ffba96f46a1b))
* close asset operation frontend loop ([#15](https://github.com/xiangnan0811/houfeng/issues/15)) ([7b89d44](https://github.com/xiangnan0811/houfeng/commit/7b89d443edddfd3daf6eec432f760b58d5089fc7))
* converge dashboard information architecture ([0ba86c0](https://github.com/xiangnan0811/houfeng/commit/0ba86c0d11638a08156f9f9a6e3c71f1c838f84e))
* dashboard 24h incident trend sparklines ([067b3af](https://github.com/xiangnan0811/houfeng/commit/067b3af688cc919ded45a3cdcdec28bf2bf4cfe2))
* enrich dashboard operating context ([0091a3c](https://github.com/xiangnan0811/houfeng/commit/0091a3c611b0ba454144a80b5014bd08b306ee32))
* extend dashboard contract ([4842bb6](https://github.com/xiangnan0811/houfeng/commit/4842bb6ba9dcc3520b6661f3bd44714ff3283456))
* make shell status counts credible ([2956978](https://github.com/xiangnan0811/houfeng/commit/29569780e3894c6b20f3c01ceb2dbc2a535a5827))
* polish dashboard visual efficiency ([6401515](https://github.com/xiangnan0811/houfeng/commit/64015159ded9ca5c41cd0c87ce4803c93cf73e92))
* polish dashboard visual focus ([570a72b](https://github.com/xiangnan0811/houfeng/commit/570a72b36bd50d4c14718d3d4e58d33d93e9a673))
* polish dashboard, nodes list, and node detail pages (P0) ([d5280a8](https://github.com/xiangnan0811/houfeng/commit/d5280a82de20bf08cdbb1eae674e6031c9081699))
* polish dashboard, nodes, and node detail pages (P1) ([df7d0f5](https://github.com/xiangnan0811/houfeng/commit/df7d0f5c1d0471398c5c302fc8653d63009bc237))
* redesign dashboard workbench ([3dedbd1](https://github.com/xiangnan0811/houfeng/commit/3dedbd1f14ae1dc73843cb3975dd275de91b52b2))
* refine dashboard system overview ([2070255](https://github.com/xiangnan0811/houfeng/commit/2070255d79283748b12b8864945274109305b7b9))
* show vps timeline history ([#14](https://github.com/xiangnan0811/houfeng/issues/14)) ([562b4b1](https://github.com/xiangnan0811/houfeng/commit/562b4b141f324f99a49389884a121abcc9a75748))
* simplify dashboard decision flow ([0db7658](https://github.com/xiangnan0811/houfeng/commit/0db7658ce12ef932601b42fc369eb9a56bd2e176))
* unify web UI surfaces across core pages ([2d92661](https://github.com/xiangnan0811/houfeng/commit/2d9266125345d3b894358b8547e9a0d2f46895f5))
* **web,center:** add group field to nodes & targets ([321aef9](https://github.com/xiangnan0811/houfeng/commit/321aef9bdf208402baa4f807c95e49a932b6c324))
* **web,center:** add node sparklines to list — 3-metric trend strip ([78fbfb4](https://github.com/xiangnan0811/houfeng/commit/78fbfb4b4511c1380a47c9d30090aad3d3542a41))
* **web,center:** targets watchtower — compact header, danger zone, latency sparklines ([65500b5](https://github.com/xiangnan0811/houfeng/commit/65500b53f62539ca748935b045c525d326f8e82a))
* **web,center:** time window selector (24h/7d/30d) on detail pages ([2665cdf](https://github.com/xiangnan0811/houfeng/commit/2665cdf1062f51946701279d0144f313f3cf0b71))
* **web:** align dashboard abnormal-node rows with watchtower ([cf7d45b](https://github.com/xiangnan0811/houfeng/commit/cf7d45bd882af168aa7629d18a42b3979d20aedf))
* **web:** align dashboard target rows with watchtower ([4ed7407](https://github.com/xiangnan0811/houfeng/commit/4ed7407a56164ee87edc78ec9927d5b768267252))
* **web:** align dashboard with v2 — DataTable migration + Hostname ([5a85db5](https://github.com/xiangnan0811/houfeng/commit/5a85db55a0d955bc193e6f14fad7922a5b48a577))
* **web:** apply FilterBar to NodesPage with §6.3 7 filters ([43af18b](https://github.com/xiangnan0811/houfeng/commit/43af18b832ca7f4d86e1baa2b11f749a3a786364))
* **web:** apply FilterBar to TargetsPage with §6.4 6 filters ([7cbf8d6](https://github.com/xiangnan0811/houfeng/commit/7cbf8d66cfb44a75d02ec67575f0f7d3b2f2bfad))
* **web:** apply v2-houfeng visual language across all pages ([1b5184c](https://github.com/xiangnan0811/houfeng/commit/1b5184c7d3dee4e5fb4e2a1024630a587f3831ad))
* **web:** EventsPage 4 missing features (backfill toggle / time segmented / grouping / load-more) ([e8c6908](https://github.com/xiangnan0811/houfeng/commit/e8c69085c5788f31d8fac58f5163c136fcd18bb4))
* **web:** polish settings page — compact grid, json preview, retention units ([32b6418](https://github.com/xiangnan0811/houfeng/commit/32b64180f474b5c027aad24b53b77d82d57411ce))
* **web:** redesign node detail as ops-first watchtower view ([67cd668](https://github.com/xiangnan0811/houfeng/commit/67cd668cda6d88d4bf4597c259df6759d63f93e3))
* **web:** redesign node list & detail pages — DataTable + interactive sparklines ([a8da262](https://github.com/xiangnan0811/houfeng/commit/a8da2626067a5b6cca80000d0785fed924755880))
* **web:** redesign node onboarding — Stepper, token UX, install template ([db37320](https://github.com/xiangnan0811/houfeng/commit/db373205b6b79e90c101a1b27089df20c13173cf))
* **web:** redesign target list & detail — DataTable + sparkline + observation table ([bba86ff](https://github.com/xiangnan0811/houfeng/commit/bba86ff5d74e193b756e3e318367ccc43af8c219))
* **web:** shared FilterBar component family ([05cb274](https://github.com/xiangnan0811/houfeng/commit/05cb2744f185fee349324eadfa4b7372cfb0386f))
* **web:** top bar with breadcrumb and global search ([57eab32](https://github.com/xiangnan0811/houfeng/commit/57eab32c8c1a967a264479af2256ce25d35d68c1))
* **web:** wire Sparkline into NodeDetailPage trend cards ([871f31f](https://github.com/xiangnan0811/houfeng/commit/871f31f8a4ba25cad5e3fe8c212af600a2cb835b))
* **web:** wrap mono on events / settings pages — closes gap [#20](https://github.com/xiangnan0811/houfeng/issues/20) ([24fd997](https://github.com/xiangnan0811/houfeng/commit/24fd997863f40b86b4285c56a84738f078d75491))


### Bug Fixes

* **agent/syncqueue:** make fsync optional so runtime tests pass on slow filesystems ([8efe172](https://github.com/xiangnan0811/houfeng/commit/8efe172566e9529cf21913a0bf20765f1bc8752b))
* **ci:** allow GitHub Actions jobs to start ([ba4846e](https://github.com/xiangnan0811/houfeng/commit/ba4846ebfba59878833bcdc3d94022f6dcc94303))
* close audit blockers ([27eb325](https://github.com/xiangnan0811/houfeng/commit/27eb325cd06cabac162951920216267b37316147))
* **db:** normalize sessions index names to idx_&lt;table&gt;_&lt;purpose&gt; (gap [#4](https://github.com/xiangnan0811/houfeng/issues/4)) ([8cbae4d](https://github.com/xiangnan0811/houfeng/commit/8cbae4d4113b1e8701d1a7d41c524997293208bc))
* stabilize runtime action sync tests ([#6](https://github.com/xiangnan0811/houfeng/issues/6)) ([ed7d5f1](https://github.com/xiangnan0811/houfeng/commit/ed7d5f174710fc746e00a03eb3730f37beff69fb))
* support macOS host sampling ([b1edb66](https://github.com/xiangnan0811/houfeng/commit/b1edb665deacddeed22c1410430ce68176adcbf0))
* **web:** clean up watchtower — remove duplicate sections, sticky header, duration ([87ea954](https://github.com/xiangnan0811/houfeng/commit/87ea954177c4e2c4e3d44615c12dfb71b578d0ca))
* **web:** clear lint baseline (4 errors) ([75d4034](https://github.com/xiangnan0811/houfeng/commit/75d403438e168c8cc1e5847796309d7e2c52a7e4))


### Documentation

* advance UI roadmap to UX-7D ([#71](https://github.com/xiangnan0811/houfeng/issues/71)) ([8b77eba](https://github.com/xiangnan0811/houfeng/commit/8b77eba9da1413a0138ab8debd3f7b07f5a862fa))
* align audit truth surfaces ([69e8c56](https://github.com/xiangnan0811/houfeng/commit/69e8c56e81f42f2b6836e61ea5817d4fcc68e5af))
* clarify gap [#3](https://github.com/xiangnan0811/houfeng/issues/3) (migration 0004 collision) cannot be renamed safely ([6a52ced](https://github.com/xiangnan0811/houfeng/commit/6a52ceddb9f1de9566b36ac400a1bcce7ed31fd8))
* **design:** supersede v1.x with v2-houfeng design language ([e049d2f](https://github.com/xiangnan0811/houfeng/commit/e049d2fdaa3f751241612d2246340fbdd93fd184))
* document dashboard deep link contracts ([c8aa7d9](https://github.com/xiangnan0811/houfeng/commit/c8aa7d94c7f2897ba64f53088d096e6550ae2932))
* draft next-phase plan and align project entry docs with V1 收口 reality ([d23071f](https://github.com/xiangnan0811/houfeng/commit/d23071f55b9f6b483341d860039093e956f679d5))
* **operations:** record 2026-05-02 live PostgreSQL smoke run ([6394b29](https://github.com/xiangnan0811/houfeng/commit/6394b29232aed3d8365094c9ca25d70882451fcb))
* record Asset Ledger roadmap completion ([8724ddc](https://github.com/xiangnan0811/houfeng/commit/8724ddcb402f6d9925478621360f521d673a6c66))
* refine asset ledger development plan ([#3](https://github.com/xiangnan0811/houfeng/issues/3)) ([8575084](https://github.com/xiangnan0811/houfeng/commit/8575084c59af9f8ffa7ff055bc62903520da6e89))
* **release:** reassess gap-checklist Closed batch 1 (Product/arch + Core model) ([dfa32fc](https://github.com/xiangnan0811/houfeng/commit/dfa32fc26e53b8e3f6874d2109ee595dcd0d3cf2))
* **release:** reassess gap-checklist Closed batch 2 (Runtime + Notifications) ([3f7cca9](https://github.com/xiangnan0811/houfeng/commit/3f7cca9aff4406624bfb6f93a9a3464e64b66bbb))
* **release:** reassess gap-checklist Closed batch 3 (UI surfaces) ([f09bdf7](https://github.com/xiangnan0811/houfeng/commit/f09bdf722683ae433a6fab8b4b88c1e42ebb54f6))
* **release:** reassess gap-checklist Closed batch 4 (Delivery + Auth + V1.x visual) ([227537d](https://github.com/xiangnan0811/houfeng/commit/227537da2c34cf69d69976b1a73573357a5c4dfc))
* **release:** reframe next-phase-plan and gap-checklist banner with reassess findings ([4cbbed9](https://github.com/xiangnan0811/houfeng/commit/4cbbed9b6220e794551f986c5b2508a9f80c1311))
* **release:** sync next-phase-plan + gap-checklist with Stage 1 完成度 ([f9ecb47](https://github.com/xiangnan0811/houfeng/commit/f9ecb472004ba4cd0efa2dc958dd605c7db75caf))
* sync 4 caveats from 2026-05-02 V1 smoke run ([92e5b6f](https://github.com/xiangnan0811/houfeng/commit/92e5b6fbbe1bc44d7326cfaaaf12807b07af640c))


### Build System

* clean. ([321aef9](https://github.com/xiangnan0811/houfeng/commit/321aef9bdf208402baa4f807c95e49a932b6c324))


### CI

* upgrade GitHub Actions to Node 24 runtime ([39c7b35](https://github.com/xiangnan0811/houfeng/commit/39c7b356532685d76cc5a0af350b10fdf5b497fa))

## Changelog

All notable changes to this project will be documented in this file.

This file is maintained by Release Please.
