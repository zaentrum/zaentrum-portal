import { Badge, Banner, Button, DataTable, EmptyState, FilterBar, Toolbar, Worklist } from '@nalet/design-system';
import type { DataTableColumn } from '@nalet/design-system';
import { ExternalLink, Plus } from 'lucide-react';
import { Link, useNavigate } from 'react-router-dom';
import { filterPeople, limitsOf, type Filters, type LimitName, type Person } from '../lib/people';
import { cellWords, externalWords, listWords, stateWords } from '../lib/peopleWords';
import type { PeopleData } from './data';
import { useLeftOut } from './limits';
import { CouldntLoad, EnabledStatus, InviteValue, Loading, RoleBadges } from './parts';
import { useNarrow } from './useNarrow';

const columnWords = listWords.columns;

export const personPath = (id: string) => `/people/${encodeURIComponent(id)}`;

// The view people: a worklist with a search and two selects, one row a person
// (a card on a phone), and add person. A row opens the person's page; rows
// have no buttons of their own. With an outside identity provider there is no
// table: the view says where people live and what to map there.
export function PeopleList({
  data,
  filters,
  onFilters,
  onAdd,
}: {
  data: PeopleData;
  filters: Filters;
  onFilters: (f: Filters) => void;
  onAdd: () => void;
}) {
  const { doc, failure } = data;
  const bundled = doc?.mode === 'bundled';

  return (
    <Worklist
      title={listWords.title}
      filterBar={
        bundled && (
          <FilterBar
            search={{ value: filters.search, onChange: (search) => onFilters({ ...filters, search }), placeholder: listWords.search, label: listWords.search }}
            filters={[
              {
                type: 'select',
                id: 'role',
                label: listWords.role,
                value: filters.role,
                onChange: (role) => onFilters({ ...filters, role: role as Filters['role'] }),
                options: [
                  { value: '', label: listWords.allRoles },
                  { value: 'admin', label: cellWords.admin },
                  { value: 'user', label: cellWords.user },
                ],
              },
              {
                type: 'select',
                id: 'status',
                label: listWords.status,
                value: filters.status,
                onChange: (status) => onFilters({ ...filters, status: status as Filters['status'] }),
                options: [
                  { value: '', label: listWords.all },
                  { value: 'enabled', label: cellWords.enabled },
                  { value: 'disabled', label: cellWords.disabled },
                ],
              },
            ]}
            onClearAll={() => onFilters({ search: '', role: '', status: '' })}
          />
        )
      }
      toolbar={
        bundled && (
          <Toolbar
            label={listWords.title}
            actions={[{ id: 'add', label: listWords.add, icon: <Plus size={15} />, emphasized: true, onSelect: onAdd }]}
          />
        )
      }
    >
      <Content data={data} filters={filters} />
      {/* Asking again failed: what was shown stays, under why. */}
      {doc && failure && (
        <Banner
          state="warning"
          actions={
            <Button variant="ghost" onClick={() => void data.reload()}>
              {stateWords.tryAgain}
            </Button>
          }
        >
          {stateWords.couldnt}
        </Banner>
      )}
    </Worklist>
  );
}

function Content({ data, filters }: { data: PeopleData; filters: Filters }) {
  const { doc, failure, now } = data;
  const narrow = useNarrow();
  const navigate = useNavigate();
  if (!doc) return failure ? <CouldntLoad failure={failure} onTryAgain={() => void data.reload()} /> : <Loading shape="rows" />;
  if (doc.mode === 'external') return <External manageUrl={doc.manageUrl} />;
  if (doc.mode === 'unavailable') return <p className="ppl-text">{doc.note}</p>;

  const shown = filterPeople(doc.people, filters);
  if (shown.length === 0) {
    return <EmptyState illustration="search" title={stateWords.noMatch} description={stateWords.noMatchText} />;
  }
  const open = (p: Person) => navigate(personPath(p.id));
  return narrow ? <Cards people={shown} now={now} /> : <PeopleTable people={shown} now={now} onOpen={open} />;
}

function Name({ p }: { p: Person }) {
  return (
    <span className="ppl-name">
      <span className="ppl-who">
        <b>{p.displayName}</b>
        {p.self && <Badge tone="blue">{cellWords.you}</Badge>}
      </span>
      {p.email && <span className="ppl-email">{p.email}</span>}
    </span>
  );
}

function PeopleTable({ people, now, onOpen }: { people: Person[]; now: number; onOpen: (p: Person) => void }) {
  const leftOut = useLeftOut();
  const columns: DataTableColumn<Person>[] = [
    { id: 'name', header: columnWords.name, cell: (p) => <Name p={p} /> },
    { id: 'username', header: columnWords.username, cell: (p) => <span className="ppl-mono">{p.username}</span>, importance: 'low' },
    { id: 'role', header: columnWords.role, cell: (p) => <RoleBadges p={p} /> },
    // In its own direction, whichever way the page reads.
    { id: 'limits', header: columnWords.limits, cell: (p) => <bdi>{limitsOf(p, leftOut)}</bdi>, importance: 'medium' },
    { id: 'status', header: columnWords.status, cell: (p) => <EnabledStatus p={p} /> },
    { id: 'invite', header: columnWords.invite, cell: (p) => <InviteValue p={p} now={now} />, importance: 'low' },
  ];
  return (
    <div className="ppl-table">
      <DataTable
        aria-label={listWords.title}
        columns={columns}
        rows={people}
        rowKey={(p) => p.id}
        rowLabel={(p) => p.displayName}
        onRowPress={onOpen}
      />
    </div>
  );
}

// On a phone each person is a card with the same facts, and the card opens
// their page: the name is its link, stretched over the card.
function Cards({ people, now }: { people: Person[]; now: number }) {
  const leftOut = useLeftOut();
  return (
    <ul className="ppl-cards" aria-label={listWords.title}>
      {people.map((p) => (
        <li key={p.id} className="ppl-card">
          <div className="ppl-name">
            <span className="ppl-who">
              <Link className="ppl-card__link" to={personPath(p.id)}>
                {p.displayName}
              </Link>
              {p.self && <Badge tone="blue">{cellWords.you}</Badge>}
            </span>
            {p.email && <span className="ppl-email">{p.email}</span>}
          </div>
          <dl className="ppl-facts">
            <dt>{columnWords.username}</dt>
            <dd className="ppl-mono">{p.username}</dd>
            <dt>{columnWords.role}</dt>
            <dd>
              <RoleBadges p={p} />
            </dd>
            <dt>{columnWords.limits}</dt>
            <dd>
              <bdi>{limitsOf(p, leftOut)}</bdi>
            </dd>
            <dt>{columnWords.status}</dt>
            <dd>
              <EnabledStatus p={p} />
            </dd>
            <dt>{columnWords.invite}</dt>
            <dd>
              <InviteValue p={p} now={now} />
            </dd>
          </dl>
        </li>
      ))}
    </ul>
  );
}

// An outside identity provider: where people live, and the claims that limit
// a person there.
function External({ manageUrl }: { manageUrl?: string }) {
  const leftOut = useLeftOut();
  const claims = Object.entries(externalWords.claims).filter(([limit]) => !leftOut.includes(limit as LimitName));
  return (
    <div className="ppl-external">
      <p className="ppl-text">{externalWords.text}</p>
      {manageUrl && (
        <p>
          <a className="nc-btn nc-btn--default nc-btn--md" href={manageUrl} target="_blank" rel="noreferrer">
            {externalWords.open} <ExternalLink size={14} aria-hidden />
          </a>
        </p>
      )}
      <p className="ppl-text">{externalWords.claimsIntro}</p>
      <ul className="ppl-claims">
        {claims.map(([limit, claim]) => (
          <li key={limit}>{claim}</li>
        ))}
      </ul>
    </div>
  );
}
