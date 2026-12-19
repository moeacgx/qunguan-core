const TAU = Math.PI * 2;
const width = 400;
const height = 416;
const clamp = (n, low, high) => Math.max(low, Math.min(high, n));
const mod = (n, d) => ((n % d) + d) % d;
const mix = (a, b, f) => a + (b - a) * f;
const random = (a, b) => mix(a, b, Math.random());

// 物理坐标固定，绘图分辨率按设备像素比调整，最多两倍。
export function createArcadeScenes(canvas) {
  const density = clamp(window.devicePixelRatio || 1, 1, 2);
  canvas.width = Math.round(width * density);
  canvas.height = Math.round(height * density);
  let ctx = canvas.getContext("2d", { alpha: false });
  ctx.scale(canvas.width / width, canvas.height / height);
  function rect(x, y, w, h, color, radius = 0) {
    ctx.fillStyle = color;
    if (!radius) {
      ctx.fillRect(x, y, w, h);
      return;
    }
    ctx.beginPath();
    ctx.roundRect(x, y, w, h, radius);
    ctx.fill();
  }
  function ellipse(x, y, rx, ry, color, angle = 0) {
    ctx.beginPath();
    ctx.ellipse(x, y, rx, ry, angle, 0, TAU);
    ctx.fillStyle = color;
    ctx.fill();
  }
  function poly(points, color) {
    ctx.beginPath();
    ctx.moveTo(points[0], points[1]);
    for (let i = 2; i < points.length; i += 2) ctx.lineTo(points[i], points[i + 1]);
    ctx.closePath();
    ctx.fillStyle = color;
    ctx.fill();
  }
  function line(x1, y1, x2, y2, color, size = 1) {
    ctx.beginPath();
    ctx.moveTo(x1, y1);
    ctx.lineTo(x2, y2);
    ctx.strokeStyle = color;
    ctx.lineWidth = size;
    ctx.stroke();
  }
  function shade(y1, y2, ...stops) {
    const g = ctx.createLinearGradient(0, y1, 0, y2);
    stops.forEach((color, index) => g.addColorStop(index / (stops.length - 1), color));
    return g;
  }
  function glow(x, y, r, color) {
    const g = ctx.createRadialGradient(x, y, 0, x, y, r);
    g.addColorStop(0, color);
    g.addColorStop(1, "transparent");
    rect(x - r, y - r, r * 2, r * 2, g);
  }
  function arc(x, y, r, from, to, color, size) {
    ctx.beginPath();
    ctx.arc(x, y, r, from, to);
    ctx.strokeStyle = color;
    ctx.lineWidth = size;
    ctx.stroke();
  }
  // 按需缓存本局用到的远景和重复图形，移动、旋转和缩放仍由每帧决定。
  function layer(paint, x = 0, y = 0, w = width, h = height) {
    let image;
    return () => {
      if (!image) {
        image = document.createElement("canvas");
        image.width = Math.ceil(w * density);
        image.height = Math.ceil(h * density);
        const previous = ctx;
        ctx = image.getContext("2d");
        ctx.scale(image.width / w, image.height / h);
        ctx.translate(-x, -y);
        paint();
        ctx = previous;
      }
      ctx.drawImage(image, x, y, w, h);
    };
  }
  function stars(amount, skyHeight) {
    for (let i = 0; i < amount; i++) {
      const x = random(0, width),
        y = random(0, skyHeight),
        r = random(0.25, 1.2);
      ellipse(x, y, r, r, "#f7f2ffbe");
      if (i % 14 === 0) {
        line(x - 3, y, x + 3, y, "#fff7", 0.65);
        line(x, y - 3, x, y + 3, "#fff7", 0.65);
      }
    }
  }
  const sunset = layer(() => {
    rect(0, 0, 400, 416, shade(0, 154, "#322264", "#6b39ac", "#dd5da8", "#ff916e", "#ffca83"));
    stars(60, 82);
    glow(218, 100, 109, "#ffba58b3");
    for (let i = 0; i < 19; i++) {
      const x = random(-28, 410),
        y = random(39, 125);
      poly([x - 38, y, x + 36, y - 1, x + 12, y + 2, x - 8, y + 2], "#ffd5ad38");
    }
    const sun = shade(44, 140, "#fff4ae", "#ffde75", "#ff8170");
    ctx.save();
    ctx.beginPath();
    ctx.arc(217, 94, 48, 0, TAU);
    ctx.clip();
    rect(160, 43, 110, 45, sun);
    for (let i = 0; i < 7; i++) rect(160, 89 + i * 8, 110, 7 - i * 0.65, sun);
    ctx.restore();
    for (let i = 0; i < 2; i++) {
      const ridge = [0, 162];
      for (let x = -12; x <= 422; x += 14) ridge.push(x, 128 + i * 9 + random(-10, 8) - Math.abs(x - 210) * 0.11);
      ridge.push(420, 162);
      poly(ridge, i ? "#795193" : "#a65994");
    }
    for (let row = 0; row < 2; row++) {
      for (let x = -5; x < 410;) {
        const w = random(7, 21),
          h = random(8, 25) + Math.pow(Math.abs(x - 208) / 200, 1.65) * random(15, 85);
        const y = 154 - h + row * 6;
        const fill = row ? "#30265a" : "#5c387e";
        rect(x, y, w, 162 - y, fill);
        rect(x + w - 2, y, 2, 159 - y, "#ffb6ac40");
        if (h > 44) {
          rect(x + 3, y - 5, w / 2, 6, fill);
          line(x + w / 2, y, x + w / 2, y - 14, fill, 1.3);
          ellipse(x + w / 2, y - 14, 1, 1, "#ffd3bc");
        }
        for (let j = y + 3; j < 151; j += 5) {
          for (let k = x + 2; k < x + w - 2; k += 4)
            if (Math.random() > 0.53) rect(k, j, 2, 1.6, j % 3 < 1 ? "#70faff9c" : "#ffbc8fbe");
        }
        x += w + random(0.2, 3);
      }
    }
    rect(0, 151, 400, 265, shade(151, 416, "#75427a", "#362b60", "#172343"));
    glow(214, 151, 68, "#ff9978a3");
  });
  const palm = layer(() => {
    poly([-4, 0, 3, 0, -10, -48, -10, -92, -14, -93, -16, -50], "#211937");
    line(-4, -4, -15, -47, "#ba517a", 1.2);
    ctx.translate(-12, -91);
    for (let i = 0; i < 8; i++) {
      ctx.save();
      ctx.rotate(i * 0.79);
      ctx.beginPath();
      ctx.moveTo(0, 2);
      ctx.quadraticCurveTo(21, -20, 44, 5);
      ctx.lineTo(24, -2);
      ctx.lineTo(22, 0);
      ctx.lineTo(20, -4);
      ctx.lineTo(16, 1);
      ctx.lineTo(13, -2);
      ctx.lineTo(10, 3);
      ctx.lineTo(0, 2);
      ctx.fillStyle = "#261a41";
      ctx.fill();
      ctx.restore();
    }
  }, -60, -140, 96, 144);
  const horizon = 151;
  const roadDepth = height - horizon;
  const carDepth = 0.768;
  const roadY = (z) => horizon + roadDepth * z;
  const roadHalf = (z) => 15 + 209 * z;
  function bend(z, curve) {
    return 200 + curve * (1 - z) * (1 - z);
  }
  function laneX(lane, z, curve) {
    return bend(z, curve) + (lane * roadHalf(z) * 2) / 3;
  }
  function ribbon(left, right, near, far, curve, color) {
    const x1 = bend(far, curve),
      x2 = bend(near, curve),
      w1 = roadHalf(far),
      w2 = roadHalf(near);
    poly(
      [
        x1 + w1 * left,
        roadY(far),
        x1 + w1 * right,
        roadY(far),
        x2 + w2 * right,
        roadY(near) + 0.5,
        x2 + w2 * left,
        roadY(near) + 0.5,
      ],
      color,
    );
  }
  // 道路中心为二次曲线，宽度线性变化，每条连续色带只需绘制一个闭合路径。
  function roadBand(left, right, curve, color) {
    ctx.beginPath();
    ctx.moveTo(bend(0, curve) + left * roadHalf(0), horizon);
    ctx.quadraticCurveTo(200 + left * roadHalf(0.5), roadY(0.5), 200 + left * roadHalf(1), height);
    ctx.lineTo(200 + right * roadHalf(1), height);
    ctx.quadraticCurveTo(200 + right * roadHalf(0.5), roadY(0.5), bend(0, curve) + right * roadHalf(0), horizon);
    ctx.closePath();
    ctx.fillStyle = color;
    ctx.fill();
  }
  function freeway(t, curve) {
    sunset();
    const road = shade(151, 416, "#6a517d", "#363452", "#22233f", "#252744");
    roadBand(-1, 1, curve, road);
    for (const side of [-1, 1]) {
      roadBand(0.976 * side, 1.012 * side, curve, "#f5e0c8");
      roadBand(1.012 * side, 1.105 * side, curve, "#ea4067");
      roadBand(0.31 * side, 0.36 * side, curve, "#fff2fa10");
    }
    for (let i = 19; i >= 0; i--) {
      const distance = i - mod(t * 3.4, 1) + 1;
      const z = 1.26 / (1 + distance * 0.57),
        far = 1.26 / (1 + (distance + 0.55) * 0.57);
      for (const side of [-1, 1]) {
        ribbon(0.322 * side, 0.349 * side, z, far, curve, "#e9e3ffdc");
        ribbon(1.012 * side, 1.105 * side, z, far, curve, "#ffe2ec");
        const x = bend(z, curve) + roadHalf(z) * 1.19 * side;
        rect(x - 2 * z, roadY(z) - 25 * z, 4 * z, 25 * z, "#231934");
        rect(x - 2 * z, roadY(z) - 25 * z, 4 * z, 6 * z, "#77fbf5");
      }
    }
    for (const side of [-1, 1]) {
      for (let j = 8; j >= 0; j--) {
        const z = 1 / (1 + (j + 1 - mod(t * 0.74 + (side === 1 ? 0.4 : 0), 1)) * 1.18);
        const x = bend(z, curve) + side * (roadHalf(z) * 1.37 + 26);
        const scale = 0.27 + 1.91 * z;
        ctx.save();
        ctx.translate(x, roadY(z));
        ctx.scale(scale * side, scale);
        palm();
        ctx.restore();
      }
      for (const distance of [1.12, 1.24]) {
        for (let j = 0; j < 20; j++) {
          const a = j / 20,
            b = (j + 1) / 20;
          line(
            bend(a, curve) + side * distance * roadHalf(a),
            roadY(a) - a * 13,
            bend(b, curve) + side * distance * roadHalf(b),
            roadY(b) - b * 13,
            distance > 1.2 ? "#ffc2aa" : "#f369a5",
            0.75 + 3 * a,
          );
        }
      }
    }
  }
  function paintCar(body, hero) {
    ellipse(0, 0, 45, 8, "#090e28a8");
    if (hero) {
      glow(0, 4, 39, "#40efff7a");
      for (const side of [-1, 1]) {
        const ex = side * 23;
        poly([ex - 5, -1, ex + 5, -1, ex + side * 5, 28], "#4dd9ff69");
        poly([ex - 3, -1, ex + 3, -1, ex, 17], "#a6ffffcb");
      }
    }
    rect(-39, -23, 15, 27, "#100f25", 3);
    rect(24, -23, 15, 27, "#100f25", 3);
    poly([-42, -18, -39, -31, -31, -35, -21, -51, 20, -51, 32, -35, 39, -31, 42, -18, 37, -6, -37, -6], body);
    poly([-27, -34, -19, -48, 19, -48, 27, -34], shade(-48, -33, "#3f2757", "#111438", "#536197"));
    poly([-23, -37, -18, -46, -8, -46, -16, -37], "#ffe4fe44");
    line(-19, -50, 19, -50, "#fff9e8", 2);
    rect(-42, -25, 84, 15, "#181627", 4);
    poly([-38, -12, 38, -12, 31, -4, -31, -4], "#0c172a");
    for (const side of [-1, 1]) {
      rect(side * 32 - 5, -37, 11, 5, body, 2);
      const lx = side * 25;
      ctx.shadowColor = "#ff204a";
      ctx.shadowBlur = 10;
      rect(lx - 12, -22, 24, 7, "#fb3154", 2);
      rect(lx - 11, -21, 22, 2, "#ffceae", 1);
      ctx.shadowBlur = 0;
      line(lx - 3, -22, lx - 3, -15, "#5a1635", 2);
      line(lx + 3, -22, lx + 3, -15, "#5a1635", 2);
      rect(lx - 4, -8, 8, 4, "#7ea6b7", 1);
      rect(lx - 3, -7, 6, 3, "#151e35", 1);
    }
    rect(-10, -16, 20, 7, "#efeedf", 1);
    if (hero) {
      rect(-31, -34, 4, 7, "#14152f");
      rect(27, -34, 4, 7, "#14152f");
      rect(-44, -36, 88, 5, "#19182f", 1);
      rect(-43, -36, 86, 1.5, "#ffd57d");
      rect(-5, -31, 10, 5, "#fff1d2");
      rect(-5, -51, 10, 3, "#fff1d2");
      ctx.fillStyle = "#13152d";
      ctx.font = "bold 6px system-ui";
      ctx.textAlign = "center";
      ctx.fillText("NX", 0, -10);
    }
  }
  const playerCar = layer(() => paintCar("#ffba37", true), -54, -60, 108, 108);
  const purpleCar = layer(() => paintCar("#bd92ff", false), -54, -60, 108, 80);
  const blueCar = layer(() => paintCar("#51bced", false), -54, -60, 108, 80);
  function car(x, y, size, sprite, tilt = 0) {
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(tilt);
    ctx.scale(size, size);
    sprite();
    ctx.restore();
  }
  const gate = layer(() => {
    rect(-51, -89, 102, 90, shade(-89, 0, "#3effdb73", "#1dfadb16", "#70ffcc69"));
    ctx.shadowColor = "#20ffca";
    ctx.shadowBlur = 12;
    for (const side of [-1, 1]) {
      rect(side * 53 - 3, -87, 6, 87, "#6effd7", 2);
      rect(side * 53 - 6, -10, 12, 11, "#eafffd", 2);
      rect(side * 53 - 1, -82, 2, 72, "#f0fff6");
    }
    rect(-56, -92, 112, 8, "#70feda", 2);
    rect(-48, -91, 96, 3, "#f3fff2");
  }, -78, -112, 156, 134);
  function gateway(x, y, scale, t) {
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(scale, scale);
    gate();
    ctx.translate(0, Math.sin(t * 7) * 3);
    for (const dy of [0, 14])
      poly([-17, -65 + dy, 0, -56 + dy, 17, -65 + dy, 17, -57 + dy, 0, -47 + dy, -17, -57 + dy], "#d0fff1");
    ctx.restore();
  }
  function raceScene(t, player, rows, steer) {
    const curve = Math.sin(t * 0.87) * 47 + 13 * Math.sin(t * 1.63);
    freeway(t, curve);
    for (const row of rows.slice().reverse()) {
      if (row.wait > 3.65 || row.wait < -0.28) continue;
      const z = carDepth / (1 + row.wait * 0.95),
        size = z / carDepth;
      for (const lane of [-1, 0, 1]) {
        const x = laneX(lane, z, curve),
          y = roadY(z);
        if (lane === row.target) gateway(x, y, size, t);
        else car(x, y, size * 0.84, lane === row.rival ? purpleCar : blueCar);
      }
    }
    car(laneX(player, carDepth, curve), roadY(carDepth), 1.05, playerCar, steer * 0.11);
  }
  const sky = layer(() => {
    rect(0, 0, 400, 416, shade(0, 416, "#2576c3", "#5acced", "#fceabf", "#ffbd9b"));
    glow(312, 98, 85, "#fff6c6");
    ellipse(312, 98, 30, 30, "#fffacc");
    for (let i = 0; i < 32; i++) {
      const x = random(-50, 400),
        y = random(30, 250);
      poly([x, y, x + 60, y - 3, x + 32, y + 1, x + 10, y + 1], "#ffffff47");
    }
  });
  function cloud(x, y, scale, fill) {
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(scale, scale);
    ellipse(3, 6, 55, 11, fill);
    ellipse(24, -1, 24, 13, fill);
    ellipse(-5, -6, 22, 23, fill);
    ellipse(-29, 0, 16, 15, fill);
    ctx.restore();
  }
  function balloon(x, y, s) {
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(s, s);
    ellipse(0, 0, 18, 20, "#fe786b");
    ellipse(0, 0, 11, 20, "#ffe7b0");
    ellipse(0, 0, 5, 20, "#fd8569");
    line(-6, 17, -3, 27, "#754749", 1);
    line(6, 17, 3, 27, "#754749", 1);
    rect(-4, 25, 8, 6, "#a96541", 1);
    ctx.restore();
  }
  function airplane(x, y, t, angle) {
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(angle);
    for (let i = 1; i <= 19; i++) {
      const step = mod(i * 5 + t * 106, 95);
      ellipse(
        -23 - step,
        2 + Math.sin(step / 20 - t * 5) * 3,
        3 + step * 0.06,
        2 + step * 0.05,
        `rgba(255,252,236,${0.65 - step * 0.0065})`,
      );
    }
    poly([-31, 0, -38, -17, -27, -16, -16, -1], "#f75238");
    poly([-28, -5, -36, -10, -34, -14, -25, -10], "#fff1bf");
    poly([-6, -4, -16, -24, -8, -25, 11, -4], "#d53d37");
    ellipse(2, -8, 12, 9, "#1a4163");
    ellipse(3, -10, 9, 6, "#70d8ef");
    ellipse(5, -13, 4, 2, "#d4faff");
    ellipse(-2, 0, 34, 11, "#b73437");
    ellipse(-2, -2, 34, 9, "#ff6435");
    poly([-33, -4, 28, -3, 28, 2, -17, 0], "#ffebbf");
    poly([-6, 1, -18, 22, -6, 22, 13, 1], "#fff1ca");
    poly([-4, 2, -15, 20, -7, 20, 12, 2], "#f84c34");
    rect(21, -10, 6, 19, "#263558", 2);
    ellipse(31, 0, 5, 4, "#ffd050");
    ellipse(31, 0, 2, 5 + Math.abs(Math.sin(t * 39)) * 17, "#ffffffd9");
    ctx.restore();
  }
  function flightScene(t, altitude, rows, pitch) {
    sky();
    for (let i = 0; i < 7; i++)
      cloud(530 - mod(i * 101 + t * 11, 700), 110 + ((i * 71) % 101), 0.62 + (i % 3) * 0.28, "#fffdf2aa");
    balloon(465 - mod(t * 19 + 210, 540), 95 + 12 * Math.sin(t * 0.9), 0.77);
    balloon(465 - mod(t * 14 + 115, 540), 177 + 14 * Math.sin(t * 0.83), 0.42);
    for (let layerIndex = 0; layerIndex < 3; layerIndex++) {
      const color = ["#5e98b1", "#37778e", "#275975"][layerIndex];
      const stride = 82 + 21 * layerIndex;
      for (let i = 0; i < 9; i++) {
        const x = 615 - mod(i * stride + t * (17 + layerIndex * 25), stride * 9);
        const y = 240 + layerIndex * 43 + Math.cos(i * 31) * 38;
        poly([x - 157, 416, x, y, x + 141, 416], color);
        poly([x - 157, 416, x, y, x - 42, 416], "#16376730");
        poly(
          [
            x - (416 - y) * 0.23,
            y + (416 - y) * 0.25,
            x,
            y,
            x + (416 - y) * 0.2,
            y + (416 - y) * 0.25,
            x + 4,
            y + (416 - y) * 0.16,
            x - 9,
            y + (416 - y) * 0.22,
          ],
          "#ffeec8da",
        );
      }
    }
    for (let i = 0; i < 12; i++)
      cloud(
        612 - mod(i * 83 + t * 73, 996),
        405 + 17 * Math.sin(i * 8),
        1.35 + (i % 4) * 0.39,
        i % 2 ? "#f8dfcf" : "#fff3d9",
      );
    for (const row of rows) {
      const x = 87 + row.wait * 150;
      if (x > 450 || x < -30) continue;
      ctx.save();
      ctx.translate(x, row.target);
      ctx.shadowColor = "#ffac18";
      ctx.shadowBlur = 12;
      ctx.beginPath();
      ctx.ellipse(0, 0, 17, 56, 0, 0, TAU);
      ctx.strokeStyle = "#d8772e";
      ctx.lineWidth = 10;
      ctx.stroke();
      ctx.strokeStyle = "#ffdc53";
      ctx.lineWidth = 7;
      ctx.stroke();
      ctx.shadowBlur = 0;
      ctx.beginPath();
      ctx.ellipse(0, 0, 16, 56, 0, Math.PI * 0.92, Math.PI * 1.8);
      ctx.strokeStyle = "#fff6be";
      ctx.lineWidth = 3;
      ctx.stroke();
      for (let i = 0; i < 4; i++) {
        const angle = t * 2.65 + (i * TAU) / 4;
        ellipse(Math.cos(angle) * 20, Math.sin(angle) * 58, 2.5, 2.5, "#fffcdc");
      }
      ctx.restore();
    }
    airplane(87, altitude, t, pitch);
  }
  const space = layer(() => {
    rect(0, 0, 400, 416, shade(0, 416, "#131331", "#232052", "#4f3085"));
    glow(66, 153, 209, "#383894cb");
    glow(375, 349, 209, "#bd3ab169");
    stars(170, 416);
    glow(200, 210, 136, "#9c72fe75");
  });
  function orbitScene(t, angle, center, half, direction) {
    space();
    for (let i = 0; i < 19; i++) {
      const x = mod(i * 83 - t * (7 + (i % 3) * 4), 441),
        y = mod(i * 97 + t * (2 + (i % 3)), 441);
      line(x, y, x + 5, y - 2, "#b8c6fa68", 1);
    }
    ctx.save();
    ctx.translate(200, 211);
    ctx.lineCap = "round";
    for (const r of [102, 143, 162]) arc(0, 0, r, 0, TAU, "#c3b6ff32", 1);
    for (let i = 0; i < 60; i++) {
      const a = (i * TAU) / 60 + t * 0.06;
      line(
        137 * Math.cos(a),
        137 * Math.sin(a),
        144 * Math.cos(a),
        144 * Math.sin(a),
        "#decaff86",
        i % 5 === 0 ? 2 : 1,
      );
    }
    ctx.save();
    ctx.rotate(-0.37);
    ctx.beginPath();
    ctx.ellipse(0, 0, 93, 24, 0, 0, TAU);
    ctx.strokeStyle = "#a598ff";
    ctx.lineWidth = 6;
    ctx.stroke();
    ellipse(0, 0, 62, 62, shade(-62, 62, "#ffc49a", "#f3789e", "#a358c2", "#47377c"));
    ctx.save();
    ctx.beginPath();
    ctx.arc(0, 0, 62, 0, TAU);
    ctx.clip();
    for (let i = 0; i < 10; i++) {
      const x = mod(t * 14 + i * 42, 188) - 94;
      rect(x - 41, -55 + i * 11, 69, 4 + (i % 4), "#fff1ed2f", 4);
    }
    ctx.restore();
    for (const w of [86, 94, 100]) {
      ctx.beginPath();
      ctx.ellipse(0, 0, w, w * 0.26, 0, 0, Math.PI);
      ctx.strokeStyle = w === 94 ? "#ffe9d5" : "#b092ed";
      ctx.lineWidth = w === 94 ? 6 : 2;
      ctx.stroke();
    }
    ctx.restore();
    arc(0, 0, 121, 0, TAU, "#111333", 19);
    arc(0, 0, 121, 0, TAU, "#514590", 12);
    ctx.shadowColor = "#31ffbe";
    ctx.shadowBlur = 19;
    arc(0, 0, 121, center - half, center + half, "#4bf4b1", 19);
    ctx.shadowBlur = 0;
    arc(0, 0, 121, center - half, center + half, "#b9ffe8", 3);
    for (let i = 0; i < 20; i++) {
      const a = angle - direction * i * 0.026;
      ellipse(121 * Math.cos(a), 121 * Math.sin(a), 7 - i * 0.33, 7 - i * 0.33, `rgba(255,205,121,${1 - i / 20})`);
    }
    const x = 121 * Math.cos(angle),
      y = 121 * Math.sin(angle);
    glow(x, y, 28, "#fff3b3");
    ellipse(x, y, 11, 11, "#ffbd41");
    ellipse(x, y, 8, 8, "#fffde9");
    ctx.restore();
  }
  // 演示模式沿预定路线自动驾驶，挑战模式使用本局新生成的目标和玩家输入。
  function demo(game, t) {
    if (game === 2) {
      orbitScene(t, t * 2.1, 1.65 + Math.floor((t * 2.1) / TAU) * TAU, 0.57, 1);
      return;
    }
    const path = game === 0 ? [0, 1, 0, -1, 1, -1] : [220, 130, 245, 311, 182, 270];
    const period = game === 0 ? 2.25 : 2.4;
    const step = Math.floor(t / period),
      fraction = mod(t, period) / period;
    const value = (offset) => path[mod(step + offset, path.length)];
    const progress = clamp((fraction - 0.12) / 0.61, 0, 1);
    const eased = progress * progress * (3 - 2 * progress);
    const position = mix(value(0), value(1), eased);
    const turn = (value(1) - value(0)) * Math.sin(progress * Math.PI);
    const rows = [0, 1, 2].map((offset) => ({
      wait: (offset - fraction) * period,
      target: value(offset),
      rival: 1,
    }));
    if (game === 0) raceScene(t, position, rows, turn);
    else flightScene(t, position, rows, turn * 0.0017);
  }

  function draw(kind, time, state) {
    if (!state) {
      demo(["race", "flight", "orbit"].indexOf(kind), time);
      return;
    }
    if (kind === "orbit") {
      const step = state.steps[state.index];
      const speed = step.target / 1000 / step.at;
      const center = state.startAngle + step.target / 1000;
      orbitScene(time, state.angle, center, Math.abs(speed) * step.window, Math.sign(speed));
      return;
    }
    const rows = state.steps.map((step) => ({
      wait: (step.at - state.frame) / 60,
      target: step.target,
      rival: step.target === 1 ? -1 : 1,
    }));
    if (kind === "race") raceScene(time, state.player, rows, state.lane - state.player);
    else flightScene(time, state.altitude, rows, state.velocity * 0.0016);
  }
  return draw;
}
