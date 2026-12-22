import { useEffect, useState } from 'react';
import { Button, Checkbox, Field, Input, Modal, Text } from '@nalet/design-system';
import { CircleCheck, ListChecks, Rocket, Trash2, Undo2 } from 'lucide-react';
import { usePortalApi, type ChartSource, type InstalledAddon } from '../lib/api';
import {
  changesPlanned,
  installBlockers,
  planCurrent,
  restorePatch,
  upgradePlanned,
  valuesPatch,
  writeState,
  type ValuesBefore,
  addonWords as words,
} from '../lib/addons';
import type { Values } from '../lib/valuesForm';
import { ChartPlan, ChartProgress, ChartValues } from './ChartPlan';
import { CHART_POLL_MS, errText, useAddonChart } from './useAddonChart';

const path = (name: string) => `/addon-charts/${encodeURIComponent(name)}`;

// UpgradeChartDialog moves a chart addon to another version (or chart link):
// the new chart is planned first, its changes against the running one shown,
// and applied only when the admin says so. Cancelling returns the addon to the
// chart it runs.
export function UpgradeChartDialog({ addon, onClose, onChanged }: { addon: InstalledAddon; onClose: () => void; onChanged: () => void }) {
  const api = usePortalApi();
  const [stage, setStage] = useState<'choose' | 'plan' | 'apply'>(upgradePlanned(addon) ? 'plan' : 'choose');
  const { chart, error: loadErr, reload } = useAddonChart(addon.key, stage === 'choose' ? 0 : CHART_POLL_MS);
  const running = chart?.lastAppliedChart ?? addon.chart?.lastApplied ?? null;
  // The spec as it was before this dialog planned the upgrade: cancelling puts
  // exactly that back, a pinned digest included.
  const [before, setBefore] = useState<ChartSource | null>(null);
  const oci = (chart?.chart.ref ?? addon.chart?.ref ?? '').toLowerCase().startsWith('oci://');
  const [version, setVersion] = useState('');
  const [link, setLink] = useState('');
  const [digest, setDigest] = useState('');
  const [busy, setBusy] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);

  const done =
    stage === 'apply' && !!chart && chart.phase === 'Ready' && !chart.suspended && chart.registered &&
    (chart.lastAppliedChart?.version ?? '') === (chart.chart.version ?? '') && chart.lastAppliedChart?.ref === chart.chart.ref;
  useEffect(() => {
    if (done) onChanged();
  }, [done, onChanged]);

  async function run(label: string, fn: () => Promise<void>) {
    setBusy(label);
    setErr(null);
    try {
      await fn();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(null);
    }
  }

  const plan = () =>
    run('plan', async () => {
      if (chart) setBefore(chart.chart);
      const body: Record<string, unknown> = oci ? { version: version.trim() } : { chart: link.trim() };
      if (digest.trim()) body.digest = digest.trim();
      await api(path(addon.key), { method: 'PATCH', body: JSON.stringify(body) });
      setStage('plan');
      onChanged();
      await reload();
    });

  const apply = () =>
    run('apply', async () => {
      await api(`${path(addon.key)}/install`, { method: 'POST' });
      setStage('apply');
      onChanged();
      await reload();
    });

  // Back to the spec before the upgrade — or, for an upgrade planned before this
  // dialog opened, to the chart that runs, unpinned — and reconciling again.
  const revert = () =>
    run('revert', async () => {
      const back: Record<string, unknown> | null = before
        ? { chart: before.ref, version: before.version ?? '', digest: before.digest ?? '' }
        : running
          ? { chart: running.ref, version: running.version ?? '' }
          : null;
      if (back) {
        await api(path(addon.key), { method: 'PATCH', body: JSON.stringify({ ...back, suspend: false }) });
        onChanged();
      }
      onClose();
    });

  const blockers = installBlockers(chart);
  const canApply = stage === 'plan' && planCurrent(chart) && blockers.length === 0;
  const footer =
    stage === 'choose' ? (
      <>
        <Button variant="ghost" size="sm" onClick={onClose}>
          cancel
        </Button>
        <Button size="sm" leading={<ListChecks size={14} />} loading={busy === 'plan'} disabled={oci ? !version.trim() : !link.trim()} onClick={plan}>
          plan
        </Button>
      </>
    ) : stage === 'plan' ? (
      <>
        <Button variant="ghost" size="sm" leading={<Undo2 size={13} />} loading={busy === 'revert'} onClick={revert}>
          cancel upgrade
        </Button>
        <Button size="sm" leading={<Rocket size={14} />} loading={busy === 'apply'} disabled={!canApply} title={canApply ? undefined : blockers.join('; ')} onClick={apply}>
          apply
        </Button>
      </>
    ) : (
      <Button size="sm" variant={done ? undefined : 'ghost'} onClick={onClose}>
        {done ? 'done' : 'close — it keeps upgrading'}
      </Button>
    );

  return (
    <Modal open width={880} closeOnBackdrop={false} onClose={onClose} title={`upgrade ${addon.title || addon.key}`} footer={footer}>
      <div className="set__form">
        <Text variant="muted" as="p">
          runs <span className="set__mono">{running ? `${running.ref} ${running.version ?? ''}` : '—'}</span>
        </Text>
        {stage === 'choose' &&
          (oci ? (
            <div className="set__row">
              <Field label="version" hint="the chart version to move to" required>
                <Input value={version} autoFocus placeholder={running?.version ?? ''} onChange={(e) => setVersion(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && version.trim() && plan()} />
              </Field>
              <Field label="digest" hint="optional: pins the chart archive">
                <Input value={digest} placeholder="sha256:…" onChange={(e) => setDigest(e.target.value)} />
              </Field>
            </div>
          ) : (
            <div className="set__row">
              <Field label="chart link" hint="an https:// link to the new chart archive" required>
                <Input value={link} autoFocus placeholder={running?.ref ?? ''} onChange={(e) => setLink(e.target.value)} />
              </Field>
              <Field label="digest" hint="optional: pins the chart archive">
                <Input value={digest} placeholder="sha256:…" onChange={(e) => setDigest(e.target.value)} />
              </Field>
            </div>
          ))}
        {stage === 'plan' && chart && (
          <>
            <Text variant="dim" as="p">
              planned: <span className="set__mono">{`${chart.chart.ref} ${chart.chart.version ?? ''}`}</span> — nothing changes until you
              apply it. Closing keeps the plan; until you apply or cancel it, the operator does not reconcile the addon.
            </Text>
            <ChartPlan chart={chart} />
          </>
        )}
        {stage === 'apply' && chart && (
          <ChartProgress chart={chart}>
            {done && (
              <span className="set__ok set__done">
                <CircleCheck size={14} /> {addon.key} runs {chart.chart.version || chart.chart.ref}.
              </span>
            )}
          </ChartProgress>
        )}
        {loadErr && <span className="set__err">{loadErr}</span>}
        {err && <span className="set__err">{err}</span>}
      </div>
    </Modal>
  );
}

// ChartValuesDialog edits a chart addon's values and secret inputs, and plans
// them before anything applies — as zae's upgrade does. Saving suspends the
// addon: the operator plans the new values and applies nothing, the dialog
// shows that plan and asks, and only "apply" installs it. Cancelling puts the
// values and the suspension back as they were; secret inputs stay as
// written, because the console never reads a secret value.
export function ChartValuesDialog({ addon, onClose, onChanged }: { addon: InstalledAddon; onClose: () => void; onChanged: () => void }) {
  const api = usePortalApi();
  const [stage, setStage] = useState<'edit' | 'plan' | 'apply'>('edit');
  const { chart, error: loadErr, reload } = useAddonChart(addon.key, stage === 'edit' ? 0 : CHART_POLL_MS);
  const [values, setValues] = useState<Values | null>(null);
  const [secrets, setSecrets] = useState<Record<string, string>>({});
  const [clears, setClears] = useState<string[]>([]);
  // wrote: the write this dialog made — the generation to plan, what to put
  // back (null when it reviews a plan it did not make), the secret inputs
  // that cannot be put back.
  const [wrote, setWrote] = useState<{ generation: number; before: ValuesBefore | null; secrets: string[] } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (chart && values === null) setValues(chart.values ?? {});
  }, [chart, values]);

  const dirty =
    !!chart && values !== null &&
    (JSON.stringify(values) !== JSON.stringify(chart.values ?? {}) || Object.keys(secrets).length > 0 || clears.length > 0);
  const secretKeys = [...new Set([...(chart?.secretKeys ?? []), ...Object.keys(secrets)])].filter((k) => !clears.includes(k));
  const state = wrote ? writeState(chart, wrote.generation) : 'planning';
  const blockers = installBlockers(chart);
  const upgrade = chart?.lastAppliedChart &&
    (chart.lastAppliedChart.ref !== chart.chart.ref || (chart.lastAppliedChart.version ?? '') !== (chart.chart.version ?? ''));
  const done = stage === 'apply' && !!chart && chart.phase === 'Ready' && !chart.suspended && chart.observedGeneration === chart.generation;
  useEffect(() => {
    if (done) onChanged();
  }, [done, onChanged]);

  async function run(label: string, fn: () => Promise<void>) {
    setBusy(label);
    setErr(null);
    try {
      await fn();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(null);
    }
  }

  const save = () =>
    run('save', async () => {
      if (!chart || !values) return;
      const before: ValuesBefore = { values: chart.values ?? null, suspended: chart.suspended };
      const acc = await api<{ generation: number }>(path(addon.key), {
        method: 'PATCH',
        body: JSON.stringify(valuesPatch(values, secrets, clears, chart.secretKeys)),
      });
      const changedSecrets = [...Object.keys(secrets), ...clears.filter((k) => chart.secretKeys.includes(k))].sort();
      setWrote({ generation: acc?.generation ?? chart.generation + 1, before, secrets: changedSecrets });
      setSecrets({});
      setClears([]);
      setStage('plan');
      onChanged();
      await reload();
    });

  // review opens a plan the dialog did not make — values saved earlier and
  // not applied: it can be applied or left, not put back.
  const review = () => {
    if (!chart) return;
    setWrote({ generation: chart.generation, before: null, secrets: [] });
    setStage('plan');
  };

  const apply = () =>
    run('apply', async () => {
      await api(`${path(addon.key)}/install`, { method: 'POST' });
      setStage('apply');
      onChanged();
      await reload();
    });

  // Back to the values and suspension it had — unless someone else has
  // written since, whose change is not this dialog's to undo.
  const putBack = () =>
    run('back', async () => {
      if (wrote?.before && state !== 'moved') {
        await api(path(addon.key), { method: 'PATCH', body: JSON.stringify(restorePatch(wrote.before)) });
        onChanged();
      }
      onClose();
    });

  const canApply = stage === 'plan' && state === 'planned' && blockers.length === 0;
  const footer =
    stage === 'edit' ? (
      <>
        <Button variant="ghost" size="sm" onClick={onClose}>
          cancel
        </Button>
        <Button size="sm" leading={<ListChecks size={14} />} loading={busy === 'save'} disabled={!dirty} onClick={save}>
          plan
        </Button>
      </>
    ) : stage === 'plan' ? (
      <>
        {wrote?.before && state !== 'moved' ? (
          <Button variant="ghost" size="sm" leading={<Undo2 size={13} />} loading={busy === 'back'} onClick={putBack}>
            cancel — put the values back
          </Button>
        ) : (
          <Button variant="ghost" size="sm" onClick={onClose}>
            close — it stays planned
          </Button>
        )}
        <Button size="sm" leading={<Rocket size={14} />} loading={busy === 'apply'} disabled={!canApply} title={canApply ? undefined : blockers.join('; ')} onClick={apply}>
          apply
        </Button>
      </>
    ) : (
      <Button size="sm" variant={done ? undefined : 'ghost'} onClick={onClose}>
        {done ? 'done' : 'close — it keeps rolling out'}
      </Button>
    );

  return (
    <Modal open width={stage === 'edit' ? 760 : 880} closeOnBackdrop={false} onClose={onClose} title={`values of ${addon.title || addon.key}`} footer={footer}>
      <div className="set__form">
        {stage === 'edit' && (
          <>
            <Text variant="muted" as="p">
              saving plans the values: the operator plans the addon with them and applies nothing until you have seen the plan
              and apply it. Secret inputs go to the addon’s values Secret and are never shown again.
            </Text>
            {changesPlanned(addon) && chart && (
              <div className="set__notice set__notice--warning">
                <b>changes are planned and not applied</b>
                <Text variant="dim">
                  until they are applied or put back, the operator does not reconcile {addon.key}.
                </Text>
                <span>
                  <Button size="sm" variant="default" leading={<ListChecks size={13} />} onClick={review}>
                    review the plan
                  </Button>
                </span>
              </div>
            )}
            {!chart && !loadErr && <Text variant="dim">reading {addon.key}…</Text>}
            {chart && values !== null && (
              <ChartValues
                chart={chart}
                values={values}
                secretKeys={secretKeys}
                disabled={!!busy}
                onValues={setValues}
                onSecret={(p, v) => {
                  setSecrets((s) => ({ ...s, [p]: v }));
                  setClears((c) => c.filter((k) => k !== p));
                }}
                onClearSecret={(p) => {
                  setClears((c) => (c.includes(p) ? c : [...c, p]));
                  setSecrets((s) => {
                    const next = { ...s };
                    delete next[p];
                    return next;
                  });
                }}
                onMoveSecrets={(moved, next) => {
                  setValues(next);
                  setSecrets((s) => ({ ...s, ...moved }));
                  setClears((c) => c.filter((k) => !(k in moved)));
                }}
              />
            )}
            {Object.keys(secrets).length + clears.length > 0 && (
              <Text variant="dim">
                unsaved: {[...Object.keys(secrets).map((k) => `set ${k}`), ...clears.map((k) => `clear ${k}`)].join(', ')}
              </Text>
            )}
          </>
        )}
        {stage === 'plan' && chart && (
          <>
            <Text variant="dim" as="p">
              planned with the new values — nothing changes until you apply it. Closing keeps the plan; until you apply or
              cancel it, the operator does not reconcile the addon.
            </Text>
            {upgrade && (
              <Text variant="dim" as="p">
                an upgrade to <span className="set__mono">{`${chart.chart.ref} ${chart.chart.version ?? ''}`}</span> is planned too:
                applying installs both.
              </Text>
            )}
            {state === 'moved' && (
              <span className="set__err">
                {addon.key} changed after these values were saved — someone else is changing it, so this dialog neither applies
                nor puts back their change. Look at it again.
              </span>
            )}
            {state !== 'moved' && <ChartPlan chart={chart} />}
            {wrote && wrote.secrets.length > 0 && (
              <Text variant="dim" as="p">
                secret inputs set or cleared here stay as written even if you cancel ({wrote.secrets.join(', ')}): the console
                never reads a secret value, so it cannot put one back.
              </Text>
            )}
          </>
        )}
        {stage === 'apply' && chart && (
          <ChartProgress chart={chart}>
            {done && (
              <span className="set__ok set__done">
                <CircleCheck size={14} /> {addon.key} runs with the new values.
              </span>
            )}
          </ChartProgress>
        )}
        {loadErr && <span className="set__err">{loadErr}</span>}
        {err && <span className="set__err">{err}</span>}
      </div>
    </Modal>
  );
}

// RemoveChartDialog removes a chart addon — or cancels one that was only
// planned. The operator's garbage collection deletes what the chart created.
export function RemoveChartDialog({
  addon,
  planOnly,
  onClose,
  onRemoved,
}: {
  addon: InstalledAddon;
  planOnly: boolean;
  onClose: () => void;
  // secretsKept: the operator keeps the addon's values Secrets.
  onRemoved: (message: string, secretsKept: boolean) => void;
}) {
  const api = usePortalApi();
  const [keep, setKeep] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const { chart } = useAddonChart(planOnly ? null : addon.key, 0);
  const kept = [...new Set(Object.values(chart?.secretRefs ?? {}).map((r) => r.name))].sort();

  async function remove() {
    setBusy(true);
    setErr(null);
    try {
      await api(`${path(addon.key)}?keepValues=${keep && !planOnly}`, { method: 'DELETE' });
      onRemoved(`${planOnly ? words.cancelled : words.removed} ${addon.key}`, keep && !planOnly);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={`${planOnly ? 'cancel' : 'remove'} ${addon.title || addon.key}`}
      footer={
        <>
          <Button variant="ghost" size="sm" onClick={onClose}>
            {planOnly ? 'keep the plan' : 'cancel'}
          </Button>
          <Button variant="danger" size="sm" leading={<Trash2 size={13} />} loading={busy} onClick={remove}>
            {planOnly ? 'cancel addon' : 'remove'}
          </Button>
        </>
      }
    >
      <div className="set__form">
        {planOnly ? (
          <Text as="p">It was planned and never installed. Cancelling deletes the plan and any secret inputs entered for it.</Text>
        ) : (
          <>
            <Text as="p">
              The operator deletes everything the chart installed — its workloads, services, volume claims and the data
              in them. The portal deletes the addon’s app, tiles and slot rows.
            </Text>
            <Field hint="the operator keeps the Secrets with the addon's secret inputs and the values it generated, labelled zaentrum.io/keep=true; plain values go with the addon. Unchecked, those Secrets go too.">
              <Checkbox label="keep values" checked={keep} onChange={(e) => setKeep(e.target.checked)} />
            </Field>
            {keep && kept.length > 0 && (
              <Text variant="dim" as="p">
                kept secret inputs: <span className="set__mono">{kept.join(', ')}</span> — adding the addon again can read them
                again by reference (secretRefs, or zae addon add --secret-ref).
              </Text>
            )}
          </>
        )}
        {err && <span className="set__err">{err}</span>}
      </div>
    </Modal>
  );
}
