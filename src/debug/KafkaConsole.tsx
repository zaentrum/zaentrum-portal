import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Card, Badge, Button, DataTable, Facts, Select, Spinner, Text, Heading, Input } from '@nalet/design-system';
import { debugWords as words } from '../lib/debugWords';
import { RefreshCw, Play, Pause, ChevronRight } from 'lucide-react';
import {
  usePortalApi,
  type KafkaTopology,
  type KafkaEvent,
} from '../lib/api';
import './kafka.css';

const LIVE_MS = 4000;

// Short label for a topic: drop the platform prefix so rows stay scannable.
function shortTopic(t: string): string {
  return t.replace(/^stube\./, '');
}

function relTime(iso?: string): string {
  if (!iso) return '—';
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return '—';
  const s = Math.max(0, Math.round((Date.now() - then) / 1000));
  if (s < 60) return `${s}s ago`;
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  return `${Math.round(s / 3600)}h ago`;
}

function hhmmss(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toISOString().slice(11, 19);
}

// The Kafka event console: the platform's live bus, from inside the portal. Top
// card is the topology (topics → partitions, consumer groups, observed activity);
// below is the live event tail (newest first, secrets redacted server-side).
// Admin-only (RequireAdmin + the API gate). Read-only — the tap never produces.
export function KafkaConsole() {
  const api = usePortalApi();

  const [topo, setTopo] = useState<KafkaTopology | null>(null);
  const [events, setEvents] = useState<KafkaEvent[]>([]);
  const [topic, setTopic] = useState('');
  const [limit, setLimit] = useState(250);
  const [filter, setFilter] = useState('');
  const [live, setLive] = useState(false);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<number | null>(null);
  const inflight = useRef(false);

  const loadTopology = useCallback(() => {
    api<KafkaTopology>('/debug/kafka/topology')
      .then(setTopo)
      .catch((e) => setErr(String(e.message ?? e)));
  }, [api]);

  const loadEvents = useCallback(
    async (quiet = false) => {
      if (quiet && inflight.current) return;
      inflight.current = true;
      if (!quiet) {
        setLoading(true);
        setErr(null);
      }
      try {
        const q = new URLSearchParams({ limit: String(limit) });
        if (topic) q.set('topic', topic);
        const ev = await api<KafkaEvent[]>(`/debug/kafka/events?${q.toString()}`);
        setEvents(ev);
      } catch (e) {
        if (!quiet) setErr(String((e as Error).message ?? e));
      } finally {
        inflight.current = false;
        setLoading(false);
      }
    },
    [api, topic, limit],
  );

  useEffect(() => {
    loadTopology();
  }, [loadTopology]);

  useEffect(() => {
    loadEvents();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [topic, limit]);

  useEffect(() => {
    if (!live) return;
    const id = setInterval(() => {
      loadEvents(true);
      loadTopology();
    }, LIVE_MS);
    return () => clearInterval(id);
  }, [live, loadEvents, loadTopology]);

  const shown = useMemo(() => {
    if (!filter.trim()) return events;
    const needle = filter.toLowerCase();
    return events.filter((e) =>
      [e.topic, e.type, e.itemId, e.key, e.payload]
        .filter(Boolean)
        .some((s) => s!.toLowerCase().includes(needle)),
    );
  }, [events, filter]);

  const unavailable = topo && !topo.available;

  return (
    <div className="kaf">
      <div className="kaf__head">
        <Heading level={1} chevron>
          events
        </Heading>
        <Facts
          items={[
            { name: words.source, value: words.kafka },
            { name: words.secrets, value: words.redacted },
          ]}
        />
      </div>

      {unavailable && (
        <Card>
          <div className="kaf__empty">
            <Text variant="muted">{topo?.note || 'Kafka introspection is unavailable.'}</Text>
          </div>
        </Card>
      )}

      {/* ─── topology ─── */}
      <Card>
        <div className="kaf__section">
          <Text variant="ui">topology</Text>
          {topo?.brokers?.length ? (
            <Facts
              items={[
                { name: words.brokers, value: topo.brokers.join(', ') },
                { name: words.topics, value: topo.topics?.length ?? 0 },
                { name: words.groups, value: topo.groups?.length ?? 0 },
              ]}
            />
          ) : (
            <span className="kaf__spin">
              <Spinner /> <Text variant="muted">loading…</Text>
            </span>
          )}
        </div>

        {topo?.topics?.length ? (
          <DataTable
            aria-label={words.topics}
            rows={topo.topics}
            rowKey={(t) => t.topic}
            dense
            stickyHeader={false}
            columns={[
              { id: 'topic', header: 'topic', cell: (t) => <span className="kaf__topic" title={t.topic}>{shortTopic(t.topic)}</span> },
              { id: 'partitions', header: 'partitions', align: 'right', importance: 'medium', cell: (t) => t.partitions },
              {
                id: 'consumers',
                header: 'consumers',
                importance: 'medium',
                cell: (t) =>
                  t.consumers?.length ? (
                    <span className="kaf__consumers">
                      {t.consumers.map((c) => (
                        <Badge key={c} tone="blue">
                          {c}
                        </Badge>
                      ))}
                    </span>
                  ) : null,
              },
              { id: 'seen', header: 'seen', align: 'right', importance: 'medium', cell: (t) => t.seen },
              { id: 'last', header: 'last', importance: 'low', cell: (t) => (t.lastEvent ? relTime(t.lastEvent) : null) },
            ]}
          />
        ) : (
          topo?.available && (
            <div className="kaf__empty">
              <Text variant="dim">no topics yet — trigger a scan to see the pipeline light up</Text>
            </div>
          )
        )}
      </Card>

      {/* ─── live events ─── */}
      <Card>
        <div className="kaf__bar">
          <label className="kaf__field">
            <Text variant="ui">topic</Text>
            <Select value={topic} onChange={(e) => setTopic(e.target.value)}>
              <option value="">all topics</option>
              {topo?.topics?.map((t) => (
                <option key={t.topic} value={t.topic}>
                  {shortTopic(t.topic)}
                </option>
              ))}
            </Select>
          </label>

          <label className="kaf__field kaf__field--sm">
            <Text variant="ui">limit</Text>
            <Select value={String(limit)} onChange={(e) => setLimit(Number(e.target.value))}>
              {[100, 250, 500].map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </Select>
          </label>

          <label className="kaf__field kaf__field--grow">
            <Text variant="ui">filter</Text>
            <Input
              placeholder="topic · type · itemId · payload…"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          </label>

          <div className="kaf__actions">
            <Button variant="default" size="sm" leading={<RefreshCw size={14} />} onClick={() => loadEvents()} loading={loading}>
              refresh
            </Button>
            <Button
              variant={live ? 'primary' : 'default'}
              size="sm"
              leading={live ? <Pause size={14} /> : <Play size={14} />}
              onClick={() => setLive((v) => !v)}
            >
              live
            </Button>
          </div>
        </div>

        <div className="kaf__meta">
          <Text variant="dim">
            {shown.length} event{shown.length === 1 ? '' : 's'}
            {filter.trim() ? ` (of ${events.length})` : ''}
          </Text>
          {live && <Badge tone="green">live</Badge>}
        </div>

        {err && (
          <Text variant="muted" className="kaf__err">
            {err}
          </Text>
        )}

        <div className="kaf__events">
          {shown.length === 0 && !loading ? (
            <div className="kaf__empty">
              <Text variant="dim">no events buffered — the tap tails live; trigger activity to populate</Text>
            </div>
          ) : (
            shown.map((e) => {
              const open = expanded === e.seq;
              return (
                <div className="kaf__ev" key={`${e.topic}-${e.partition}-${e.offset}-${e.seq}`}>
                  <button
                    className="kaf__evhead"
                    onClick={() => setExpanded(open ? null : e.seq)}
                    aria-expanded={open}
                  >
                    <ChevronRight size={13} className={open ? 'kaf__chev kaf__chev--open' : 'kaf__chev'} />
                    <span className="kaf__time">{hhmmss(e.time)}</span>
                    <span className="kaf__evtopic">{shortTopic(e.topic)}</span>
                    {e.type ? <Badge tone="blue">{e.type}</Badge> : null}
                    {e.itemId ? <span className="kaf__item">{e.itemId}</span> : null}
                    <span className="kaf__off">
                      <span>
                        {words.partition} {e.partition}
                      </span>
                      <span>
                        {words.offset} {e.offset}
                      </span>
                    </span>
                  </button>
                  {open && <pre className="kaf__payload">{e.payload}</pre>}
                </div>
              );
            })
          )}
        </div>
      </Card>
    </div>
  );
}
