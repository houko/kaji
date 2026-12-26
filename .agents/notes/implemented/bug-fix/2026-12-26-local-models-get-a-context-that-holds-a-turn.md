# Agent Note: Local models get a context that holds a turn

Status: implemented

## Problem

Kaji's own agent talks to Ollama through its OpenAI-compatible address. That address takes no context size, so Ollama loads the model with its default, which is 4,096 tokens on a computer with less than 24 GB of graphics memory. The agent's instructions, the project's rules and one file fill that. Ollama then drops the oldest messages without a word and answers with a 200, so the model forgets what it was asked. The agent did not know the size either and never summed a conversation up.

## Decision

Before a turn the daemon asks the service for `/api/version`. When that is Ollama, it has the model loaded with a context that holds a turn and sends the turn's requests to Ollama's own `/api/chat`, which takes a size.

- **The size**: 32,768 tokens, or the model's own limit when that is lower. A computer with much memory loads models with more, and then that size stays; only a first load without a size tells. When 32,768 do not fit in memory, 16,384 and 8,192 are tried. When none does, the turn runs as before.
- **The owner's choice counts**: a model with `num_ctx` in its Modelfile and an Ollama with `OLLAMA_CONTEXT_LENGTH` keep their size and their address.
- **Nothing is dropped in silence**: requests go out with `truncate` and `shift` off, so a conversation that does not fit is refused, and the agent sums it up and asks again. It knows the size, so it mostly does so before.
- **Ollama's own code translates**: the request and the stream are converted with `github.com/ollama/ollama/openai`, the package its server uses for the same address, through the HTTP client the agent library lets an application set.
- Models that run at ollama.com have sizes of their own and stay on the usual address. A service that is something else is asked once in ten minutes.

## Alternatives considered

- **Load the model once with a larger size and keep the address**: the scheduler reloads a model whose size was chosen for every request that names none (`reloadReason` in `server/sched.go`), back to 4,096.
- **Create a model of our own with `num_ctx`**: the way Ollama's documentation describes, but it puts a model into the user's list that nobody asked for.
- **Only say that the context is too small**: every new user of a local model would have to find and set a variable before the first turn works.
- **Choose the size from each request, as alma does**: a growing conversation then reloads the model again and again. One size for a model reloads it once.

## Consequences

- The daemon depends on `github.com/ollama/ollama` v0.40.26 (MIT); only its `api` and `openai` packages and what these import are compiled.
- The first turn after a model was unloaded can load it twice, once to learn the default and once with the larger size.
- A larger context takes more memory, so a model that just fitted the graphics memory may run partly on the processor. A smaller `num_ctx` in its Modelfile brings that back.
- Whole numbers over 2^53 in a tool call's arguments lose digits, as Ollama's Go client reads them as floating point.
- Other local servers, such as llama.cpp and LM Studio, set their size when they load a model and are not changed.

## Verification

`TestKajiAgentGivesALocalModelRoom` runs a turn with a command against a stand-in for Ollama that loads, refuses and reports sizes as the real one does, `TestKajiAgentTakesTheContextThereIs` covers much, little and too little memory and a chosen size, and `TestOllamaRefusalsReachTheAgent` the errors. No real Ollama ran.
