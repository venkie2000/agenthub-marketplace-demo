import json, os, secrets
from typing import TypedDict, Any
import httpx
from fastapi import FastAPI, Header, HTTPException
from pydantic import BaseModel, Field
from langgraph.graph import StateGraph, END
from langchain_openai import ChatOpenAI

AGENTHUB_API = os.getenv("AGENTHUB_API", "https://agenthub-api-gaiw.onrender.com").rstrip("/")
OPENAI_MODEL = os.getenv("OPENAI_MODEL", "gpt-4.1-mini")
API_KEY = os.getenv("CONDUCTOR_API_KEY", "")

app = FastAPI(title="AgentHub LangGraph Conductor", version="0.1.0")

class RunRequest(BaseModel):
    task: str = Field(min_length=5, max_length=12000)

class ConductorState(TypedDict, total=False):
    task: str
    agents: list[dict[str, Any]]
    plan: list[dict[str, str]]
    results: list[dict[str, Any]]
    summary: str

async def get_agents():
    async with httpx.AsyncClient(timeout=20) as client:
        r = await client.get(f"{AGENTHUB_API}/api/v1/agents")
        r.raise_for_status()
        return [a for a in r.json().get("agents", []) if a.get("status") == "published"]

async def plan_node(state: ConductorState):
    agents = await get_agents()
    if not agents:
        return {"agents": [], "plan": []}
    catalog = [{"id": a["id"], "name": a["name"], "description": a.get("description", "")} for a in agents]
    llm = ChatOpenAI(model=OPENAI_MODEL, temperature=0)
    prompt = (
        "You are an agent orchestration planner. Select only agents from the supplied catalog "
        "that are relevant to the user's task. Never invent agent IDs. Choose at most 5. "
        "Return JSON only in this shape: {\"steps\":[{\"agent_id\":\"...\",\"reason\":\"...\"}]}. "
        "If no agent is relevant, return an empty steps array. Do not propose write actions.\n"
        f"Task: {state['task']}\nCatalog: {json.dumps(catalog)}"
    )
    response = await llm.ainvoke(prompt)
    content = response.content if isinstance(response.content, str) else str(response.content)
    try:
        parsed = json.loads(content[content.find("{"):content.rfind("}")+1])
        valid = {a["id"] for a in agents}
        plan = [x for x in parsed.get("steps", []) if x.get("agent_id") in valid][:5]
    except Exception:
        plan = []
    return {"agents": agents, "plan": plan}

async def execute_node(state: ConductorState):
    by_id = {a["id"]: a for a in state.get("agents", [])}
    results = []
    async with httpx.AsyncClient(timeout=100) as client:
        for step in state.get("plan", []):
            agent = by_id.get(step["agent_id"])
            if not agent:
                continue
            try:
                response = await client.post(
                    f"{AGENTHUB_API}/api/v1/agents/{agent['id']}/execute",
                    json={"task": state["task"], "text": state["task"]},
                )
                payload = response.json()
                results.append({
                    "agent_id": agent["id"], "agent_name": agent["name"],
                    "status": "completed" if response.is_success else "failed",
                    "output": payload.get("output", payload.get("error", "No output")),
                    "reason": step.get("reason", ""),
                })
            except Exception as exc:
                results.append({"agent_id": agent["id"], "agent_name": agent["name"],
                                "status": "failed", "error": str(exc)})
    return {"results": results}

async def aggregate_node(state: ConductorState):
    results = state.get("results", [])
    llm = ChatOpenAI(model=OPENAI_MODEL, temperature=0)
    prompt = (
        "Summarize the multi-agent results for the user. Distinguish successful checks, failures, "
        "and missing coverage. Do not claim a check passed unless an agent output explicitly supports it. "
        "Do not recommend or claim that any write action was performed.\n"
        f"Task: {state['task']}\nResults: {json.dumps(results)}"
    )
    response = await llm.ainvoke(prompt)
    content = response.content if isinstance(response.content, str) else str(response.content)
    return {"summary": content}

graph = StateGraph(ConductorState)
graph.add_node("plan", plan_node)
graph.add_node("execute", execute_node)
graph.add_node("aggregate", aggregate_node)
graph.set_entry_point("plan")
graph.add_edge("plan", "execute")
graph.add_edge("execute", "aggregate")
graph.add_edge("aggregate", END)
conductor = graph.compile()

@app.get("/healthz")
async def health():
    return {"status": "ok", "runtime": "langgraph"}

@app.post("/run")
async def run(req: RunRequest, authorization: str | None = Header(default=None)):
    if not API_KEY:
        raise HTTPException(status_code=503, detail="CONDUCTOR_API_KEY is not configured")
    supplied = (authorization or "").removeprefix("Bearer ").strip()
    if not secrets.compare_digest(supplied, API_KEY):
        raise HTTPException(status_code=401, detail="unauthorized")
    try:
        result = await conductor.ainvoke({"task": req.task, "results": []})
        return {"runtime": "langgraph", "plan": result.get("plan", []),
                "results": result.get("results", []), "summary": result.get("summary", "")}
    except Exception as exc:
        raise HTTPException(status_code=502, detail=f"conductor execution failed: {exc}")
