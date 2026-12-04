import { useEffect, useMemo, useRef, useState } from 'react';

/* RPM 折线图：canvas 自绘，不引入图表库。
   视觉遵循 HIG：数据最突出，网格与标签退后；深色模式重新取色。 */

function readToken(name, fallback) {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return value || fallback;
}

function hexToRgba(hex, alpha) {
  const value = hex.replace('#', '');
  if (value.length === 3) {
    const r = parseInt(value[0] + value[0], 16);
    const g = parseInt(value[1] + value[1], 16);
    const b = parseInt(value[2] + value[2], 16);
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  if (value.length === 6) {
    const r = parseInt(value.slice(0, 2), 16);
    const g = parseInt(value.slice(2, 4), 16);
    const b = parseInt(value.slice(4, 6), 16);
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  return `rgba(0, 102, 204, ${alpha})`;
}

function niceCeil(value) {
  if (value <= 4) return 4;
  const pow = Math.pow(10, Math.floor(Math.log10(value)));
  const n = value / pow;
  const step = n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10;
  return step * pow;
}

export function Chart({ data = [], height = 180, label = '每分钟请求数' }) {
  const canvasRef = useRef(null);
  const [themeVersion, setThemeVersion] = useState(0);
  const points = useMemo(
    () => (Array.isArray(data) ? data.filter((n) => Number.isFinite(n)) : []),
    [data]
  );
  const last = points.length ? points[points.length - 1] : 0;
  const peak = points.length ? Math.max(...points) : 0;
  const total = points.reduce((sum, n) => sum + n, 0);

  /* 主题切换时重绘（canvas 无法使用 CSS 变量） */
  useEffect(() => {
    const observer = new MutationObserver(() => setThemeVersion((v) => v + 1));
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-theme'],
    });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return undefined;

    const draw = () => {
      const rect = canvas.getBoundingClientRect();
      const width = Math.max(rect.width, 240);
      const cssHeight = Math.max(rect.height, height);
      const dpr = window.devicePixelRatio || 1;

      canvas.width = Math.round(width * dpr);
      canvas.height = Math.round(cssHeight * dpr);

      const ctx = canvas.getContext('2d');
      if (!ctx) return;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, width, cssHeight);

      const accent = readToken('--accent', '#0066CC');
      const gridColor = readToken('--separator', 'rgba(0,0,0,0.09)');
      const labelColor = readToken('--content-tertiary', '#75757C');
      const surface = readToken('--surface', '#FFFFFF');
      const fontFamily = readToken('--font-ui', 'system-ui, sans-serif');

      const pad = { top: 10, right: 8, bottom: 22, left: 30 };
      const plotW = width - pad.left - pad.right;
      const plotH = cssHeight - pad.top - pad.bottom;
      if (plotW <= 0 || plotH <= 0) return;

      const maxValue = Math.max(peak, 1);
      const scaleMax = niceCeil(maxValue);
      const ticks = [0, Math.round(scaleMax / 2), scaleMax];

      /* 网格与 Y 轴刻度：细分隔线，数字退后 */
      ctx.font = `10px ${fontFamily}`;
      ctx.textAlign = 'right';
      ctx.textBaseline = 'middle';
      ticks.forEach((tick) => {
        const y = pad.top + plotH - (tick / scaleMax) * plotH;
        ctx.strokeStyle = gridColor;
        ctx.lineWidth = 1;
        ctx.setLineDash([2, 3]);
        ctx.beginPath();
        ctx.moveTo(pad.left, y);
        ctx.lineTo(width - pad.right, y);
        ctx.stroke();
        ctx.setLineDash([]);
        ctx.fillStyle = labelColor;
        ctx.fillText(String(tick), pad.left - 6, y);
      });

      const coords = points.map((value, index) => {
        const x = pad.left + (index / Math.max(points.length - 1, 1)) * plotW;
        const y = pad.top + plotH - (Math.min(value, scaleMax) / scaleMax) * plotH;
        return { x, y };
      });

      if (coords.length >= 2) {
        const area = ctx.createLinearGradient(0, pad.top, 0, pad.top + plotH);
        area.addColorStop(0, hexToRgba(accent, 0.18));
        area.addColorStop(1, hexToRgba(accent, 0));

        ctx.beginPath();
        ctx.moveTo(coords[0].x, coords[0].y);
        for (let i = 1; i < coords.length; i += 1) {
          ctx.lineTo(coords[i].x, coords[i].y);
        }
        ctx.lineTo(coords[coords.length - 1].x, pad.top + plotH);
        ctx.lineTo(coords[0].x, pad.top + plotH);
        ctx.closePath();
        ctx.fillStyle = area;
        ctx.fill();

        ctx.beginPath();
        ctx.moveTo(coords[0].x, coords[0].y);
        for (let i = 1; i < coords.length; i += 1) {
          ctx.lineTo(coords[i].x, coords[i].y);
        }
        ctx.strokeStyle = accent;
        ctx.lineWidth = 2;
        ctx.lineJoin = 'round';
        ctx.lineCap = 'round';
        ctx.stroke();

        const end = coords[coords.length - 1];
        ctx.beginPath();
        ctx.arc(end.x, end.y, 4.5, 0, Math.PI * 2);
        ctx.fillStyle = surface;
        ctx.fill();
        ctx.beginPath();
        ctx.arc(end.x, end.y, 2.5, 0, Math.PI * 2);
        ctx.fillStyle = accent;
        ctx.fill();
      } else if (coords.length === 1) {
        ctx.beginPath();
        ctx.arc(coords[0].x, coords[0].y, 2.5, 0, Math.PI * 2);
        ctx.fillStyle = accent;
        ctx.fill();
      }

      /* X 轴说明：只看时间范围，不堆刻度 */
      ctx.fillStyle = labelColor;
      ctx.font = `10.5px ${fontFamily}`;
      ctx.textBaseline = 'alphabetic';
      ctx.textAlign = 'left';
      ctx.fillText('60 秒前', pad.left, cssHeight - 6);
      ctx.textAlign = 'right';
      ctx.fillText('现在', width - pad.right, cssHeight - 6);
    };

    draw();
    const observer = new ResizeObserver(draw);
    observer.observe(canvas);
    return () => observer.disconnect();
  }, [points, height, themeVersion]);

  return (
    <figure className="chart-figure">
      <canvas
        ref={canvasRef}
        className="chart-canvas"
        style={{ height }}
        role="img"
        aria-label={`最近 60 秒${label}折线图：当前每分钟 ${last} 次，峰值 ${peak} 次，合计 ${total} 次请求`}
      />
    </figure>
  );
}

export const RpmChart = Chart;
