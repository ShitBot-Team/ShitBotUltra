import { scopedClient } from '../../api/client.js';
import { esc } from '../../shared/format.js';

export function tasksAPI(signal) {
  const call = scopedClient(signal);
  return {
    snapshot: () => call('tasks'),
    run: (taskID, requestID, revision) => call(`tasks/${esc(taskID)}/run`, {
      method: 'POST',
      body: { request_id: requestID, revision }
    }),
    runs: (taskID = '', limit = 100, offset = 0) => {
      const query = new URLSearchParams({ limit: String(limit), offset: String(offset) });
      if (taskID) query.set('task_id', taskID);
      return call('task-runs?' + query.toString());
    },
    getRun: id => call('task-runs/' + esc(id))
  };
}
