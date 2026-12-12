import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type { TaskRun, TaskRunsResponse, TaskSnapshot } from '@/types/api';

export function tasksAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    snapshot: () => call<TaskSnapshot>('tasks'),
    run: (taskID: string, requestID: string, revision: string) =>
      call<TaskRun>(`tasks/${esc(taskID)}/run`, {
        method: 'POST',
        body: { request_id: requestID, revision },
      }),
    runs: (taskID = '', limit = 100, offset = 0) => {
      const query = new URLSearchParams({ limit: String(limit), offset: String(offset) });
      if (taskID) query.set('task_id', taskID);
      return call<TaskRunsResponse>('task-runs?' + query.toString());
    },
    getRun: (id: string) => call<TaskRun>('task-runs/' + esc(id)),
  };
}
