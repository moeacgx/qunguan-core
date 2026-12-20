export const games = {
  race: { name: "落日飞驰", version: "2026.12", unit: "过门", rule: "左右滑动或点按换道，避开车流，穿过随机数量的绿色光门。" },
  flight: { name: "云海穿梭", version: "2026.12", unit: "穿环", rule: "按住上升，松开下降，穿过随机数量的金色光环。" },
  orbit: { name: "星环对拍", version: "2026.12", unit: "命中", rule: "光点进入绿色弧段时点按，命中随机数量。" },
};

export const arcadeProtocol = 3;
export const fps = 60;
export const countdown = 1450;

export function validChallenge(data) {
  const game = games[data?.kind];
  return Boolean(
    game &&
      data.protocol === arcadeProtocol &&
      data.version === game.version &&
      Number.isInteger(data.goal) &&
      data.goal >= 5 &&
      Number.isInteger(data.mistakes) &&
      data.mistakes >= 2 &&
      Number.isInteger(data.total_steps) &&
      data.total_steps >= data.goal &&
      Array.isArray(data.steps) &&
      data.steps.length > 0 &&
      data.steps.length <= 2,
  );
}

// 试玩在本地出题，没有正式局的 ID 和解禁权限。
export function practiceSteps(kind) {
  const between = (from, to) => from + Math.floor(Math.random() * (to - from + 1));
  let at = 161;
  let lane = 0;
  return Array.from({ length: 7 }, (_, i) => {
    if (kind === "orbit") {
      const target = between(34, 54) * 100;
      return {
        at: Math.floor((target * fps) / ((between(185, 231) + i * 5) * 10)),
        target: Math.random() < 0.5 ? -target : target,
        window: between(14, 19),
      };
    }
    if (i) at += between(125, 148);
    if (kind === "flight") return { at, target: i % 2 ? between(251, 305) : between(109, 154) };
    lane = [-1, 0, 1].filter((value) => value !== lane)[between(0, 1)];
    return { at, target: lane };
  });
}

export function createRound(kind, steps, goal = 5, mistakes = 3, totalSteps = steps.length) {
  return {
    kind,
    steps: [...steps],
    goal,
    mistakes,
    totalSteps,
    frame: 0,
    index: 0,
    score: 0,
    lives: mistakes,
    lane: 0,
    player: 0,
    altitude: 211,
    velocity: 0,
    lifting: false,
    angle: -Math.PI / 2,
    startAngle: -Math.PI / 2,
    lastRing: 0,
    moves: [],
    inputs: [],
  };
}

// 与服务端按相同的 60 Hz 推进。记录按键变化和生效帧，避免依赖屏幕刷新率。
export function advance(round) {
  const step = round.steps[round.index];
  round.frame++;
  const tap = round.inputs.length > 0;
  for (const action of round.inputs) {
    round.moves.push([round.frame, action]);
    if (round.kind === "race") round.lane = Math.min(1, Math.max(-1, round.lane + action));
    if (round.kind === "flight") round.lifting = action === 1;
  }
  round.inputs.length = 0;
  let hit;
  if (round.kind === "race") {
    round.player += (round.lane - round.player) * 0.195;
    if (round.frame < step.at) return;
    hit = Math.abs(step.target - round.player) < 0.47;
  } else if (round.kind === "flight") {
    round.velocity += ((round.lifting ? -156 : 113) - round.velocity) * 0.154;
    round.altitude = Math.max(48, Math.min(368, round.altitude + round.velocity / fps));
    if (round.frame < step.at) return;
    hit = Math.abs(step.target - round.altitude) < 53;
  } else {
    const frames = round.frame - round.lastRing;
    round.angle = round.startAngle + ((step.target / 1000) * frames) / step.at;
    if (!tap && frames <= step.at + step.window) return;
    hit = tap && Math.abs(frames - step.at) <= step.window;
    round.lastRing = round.frame;
    round.startAngle = round.angle;
  }
  round.index++;
  if (hit) round.score++;
  else round.lives--;
  return hit;
}
