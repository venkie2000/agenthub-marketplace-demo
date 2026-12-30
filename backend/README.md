# AgentHub API prototype

Go REST API for the AgentHub marketplace demo.

## Run locally

```bash
cd backend
go mod tidy
go run .
```

Health: `GET /healthz`  
Agents: `GET /api/v1/agents`  
Create draft: `POST /api/v1/agents`  
Execute demo: `POST /api/v1/agents/{id}/execute`  
Executions: `GET /api/v1/executions`

This prototype stores data in memory; restart clears created agents and execution history. Agent execution is simulated and does not contact real infrastructure. Add authentication, persistent storage, secrets management and sandboxing before production use.
