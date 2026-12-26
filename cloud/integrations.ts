import {el, panel} from './ui.js';
import type {API} from './types.js';

type Connection = {
  project: string; repository: string; repositoryId: string; revision: string;
  installationId: number; accountId: number; fleetProjectId?: string;
  repositoryMoved?: boolean; checkReader?: boolean; pairedFleetProjectId?: string; xcode: boolean; gradle: boolean;
};
type Settings = {installUrl: string; registrationOrganization?: string; registrationLogin?: boolean; projects: Connection[]};

export async function registerApp(parent: HTMLElement, api: API, path: string) {
  const setup = await api<{action: string; manifest: object} | {resume: true}>(path, 'POST');
  if (!parent.isConnected) return;
  if ('resume' in setup) {
    location.assign('/auth/github');
    return;
  }
  const form = el('form');
  form.method = 'POST';
  form.action = setup.action;
  const field = el('input');
  field.type = 'hidden';
  field.name = 'manifest';
  field.value = JSON.stringify(setup.manifest);
  form.append(field);
  parent.append(form);
  form.submit();
  form.remove();
}

export function integrations(team: string, api: API): HTMLElement {
  const section = panel('GitHub App & LayerFleet', 'Select repositories on GitHub, then verify each project here. Connecting a repository leaves both build caches off.');
  const url = '/api/teams/' + encodeURIComponent(team) + '/integrations';
  const content = el('div', 'Loading connections…', 'connections');
  const message = el('p', '', 'muted');
  message.setAttribute('role', 'status');
  section.append(content, message);
  let busy = false;

  function action(label: string, task: () => Promise<void>, style = '') {
    const button = el('button', label, style);
    button.type = 'button';
    button.onclick = async () => {
      if (busy || !section.isConnected) return;
      busy = true;
      content.inert = true;
      message.className = 'muted';
      message.textContent = 'Checking settings…';
      try { await task(); }
      catch (error) {
        message.className = 'error';
        message.textContent = error instanceof Error ? error.message : 'Settings unavailable. Refresh to try again.';
      } finally { busy = false; content.inert = false; }
    };
    return button;
  }

  async function load() {
    const data = await api<Settings>(url);
    if (!section.isConnected) return;
    content.replaceChildren();
    if (data.installUrl) {
      const install = el('a', 'Install or configure on GitHub ↗', 'primary');
      install.href = data.installUrl;
      install.target = '_blank';
      install.rel = 'noopener noreferrer';
      content.append(install, el('p', 'We recommend “Only select repositories”. With “All repositories”, you still connect each project separately. LayerCache requests read-only access to one repository at a time. You need administrator access in both LayerCache and GitHub.', 'muted'));
    } else if (data.registrationOrganization) {
      const org = data.registrationOrganization;
      content.append(
        el('strong', 'Register a GitHub App for ' + org),
        el('p', 'GitHub requires “Any account” visibility for installations across organizations and personal accounts. Access is read-only for Actions, Contents, Pull requests and Metadata. Choose individual repositories after registration.', 'muted'),
        el('p', data.registrationLogin
          ? 'Authorize the App with your original GitHub account to finish setup. You can then use Continue with GitHub. All projects stay disconnected.'
          : 'GitHub sends the private key directly to LayerCache. Registration leaves every project disconnected.', 'muted'),
        action('Register on GitHub', () => registerApp(section, api, url + '/manifest'), 'primary'),
      );
    } else {
      content.append(el('p', 'Ask your operator to register the GitHub App and configure the server key. Existing cache access stays unchanged.', 'muted'));
    }
    if (!data.projects.length) content.append(el('p', 'Register a team project first.', 'muted'));
    for (const row of data.projects) {
      const group = el('div', '', 'connection-row');
      const info = el('div', '', 'connection-info');
      info.append(el('strong', row.repository), el('span', row.project + ' · Repository ' + row.repositoryId, 'muted'));
      const actions = el('div', '', 'connection-actions');
      group.append(info, actions);
      content.append(group);
      const change = async (operation: string, result: string, extra = {}) => {
        await api(url, 'POST', {project: row.project, revision: row.revision, action: operation, ...extra});
        if (!section.isConnected) return;
        await load();
        message.textContent = row.repository + ' · ' + result;
      };
      if (row.repositoryMoved) {
        info.append(el('span', 'Repository moved. Connection blocked until the operator reconciles the owner and repository ID.', 'error'));
        if (!row.revision) continue;
      } else if (row.checkReader) {
        info.append(el('span', row.revision && data.installUrl ? 'Check evidence · Access verified on each lookup' : 'Check evidence · Waiting for connection', 'muted'));
      }
      if (!row.revision) {
        info.append(el('span', 'Not connected', 'connection-state'));
        if (data.installUrl) actions.append(action('Verify & connect', () => change('connect', 'Verified and connected.')));
        continue;
      }
      info.append(el('span', 'Linked · Installation ' + row.installationId + ' · Account ' + row.accountId, 'connection-state linked'));
      if (data.installUrl && !row.repositoryMoved) actions.append(action('Verify access', () => change('verify', 'GitHub access verified.')));
      actions.append(action('Disconnect', async () => {
        if (window.confirm('Disconnect ' + row.repository + '? This stops App reads and revokes LayerFleet grants for this project.')) {
          await change('disconnect', 'Disconnected.');
        } else message.textContent = '';
      }, 'danger'));
      if (row.repositoryMoved) continue;
      const enabled = row.pairedFleetProjectId && (!row.fleetProjectId || row.fleetProjectId === row.pairedFleetProjectId) && data.installUrl;
      if (!enabled) {
        info.append(el('span', 'LayerFleet unavailable. Ask your operator to check the project pairing.', 'muted'));
        if (row.xcode || row.gradle) actions.append(action('Disable builds', () => change('builds', 'Build caches disabled.', {xcode: false, gradle: false})));
        continue;
      }
      const builds = el('div', '', 'connection-builds');
      builds.append(el('span', 'LayerFleet · ' + row.pairedFleetProjectId));
      for (const kind of ['xcode', 'gradle'] as const) {
        const name = kind === 'xcode' ? 'Xcode' : 'Gradle';
        const control = action(name + (row[kind] ? ' on' : ' off'), () =>
          change('builds', name + (row[kind] ? ' disabled.' : ' enabled.'), {xcode: row.xcode, gradle: row.gradle, [kind]: !row[kind]}));
        control.setAttribute('aria-pressed', String(row[kind]));
        control.setAttribute('aria-label', name + ' cache for ' + row.repository);
        builds.append(control);
      }
      group.append(builds);
    }
  }
  void load().catch(() => content.replaceChildren(el('span', 'Connections unavailable. Refresh to try again.', 'error')));
  return section;
}
