let model;
let queue = Promise.resolve();
const embeddings = new Map();

function getModel() {
  model ??=
    import("https://cdn.jsdelivr.net/npm/@huggingface/transformers@3.8.1/dist/transformers.min.js")
      .then(({ env, pipeline }) => {
        env.allowLocalModels = false;
        env.backends.onnx.wasm.numThreads = 1;
        return pipeline("feature-extraction", "Xenova/all-MiniLM-L6-v2", {
          device: "wasm",
          dtype: "q8",
        });
      })
      .catch((error) => {
        model = undefined;
        throw error;
      });
  return model;
}

export function searchMeaning(query, chats, isCurrent) {
  const search = queue.then(async () => {
    if (!isCurrent()) return [];
    const embed = await getModel();
    if (!isCurrent()) return [];
    const options = { pooling: "mean", normalize: true };
    const texts = new Set(
      chats.flatMap((chat) => chat.messages.map((message) => message.text)),
    );
    const missing = [...texts].filter((text) => !embeddings.has(text));
    if (missing.length) {
      const { dims, data } = await embed(missing, options);
      missing.forEach((text, index) => {
        embeddings.set(
          text,
          data.slice(index * dims[1], (index + 1) * dims[1]),
        );
      });
    }
    if (!isCurrent()) return [];
    const { data: queryVector } = await embed(query, options);
    return chats
      .flatMap((chat) => {
        let best;
        chat.messages.forEach(({ text }, index) => {
          const vector = embeddings.get(text);
          const similarity = vector.reduce(
            (sum, component, i) => sum + component * queryVector[i],
            0,
          );
          if (similarity >= 0.32 && (!best || similarity > best.similarity)) {
            best = { chat, index, similarity };
          }
        });
        return best ? [best] : [];
      })
      .sort((a, b) => b.similarity - a.similarity)
      .slice(0, 5);
  });
  queue = search.catch(() => {});
  return search;
}
