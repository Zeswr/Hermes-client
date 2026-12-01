package app.hermes.phone;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.SurfaceTexture;
import android.graphics.ImageFormat;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraDevice;
import android.hardware.camera2.CameraManager;
import android.hardware.camera2.CaptureRequest;
import android.hardware.camera2.params.StreamConfigurationMap;
import android.media.Image;
import android.media.ImageReader;
import android.os.Bundle;
import android.os.Handler;
import android.os.HandlerThread;
import android.util.Size;
import android.view.Gravity;
import android.view.Surface;
import android.view.TextureView;
import android.widget.FrameLayout;
import android.widget.TextView;
import android.widget.Toast;

import java.nio.ByteBuffer;
import java.util.Arrays;

import app.hermes.common.L;
import app.hermes.mobile.Mobile;

/**
 * Scans a QR code with the camera (Camera2; the decoding is gozxing in Go)
 * and returns its text as "text".
 */
public class ScanActivity extends Activity {
    private TextureView preview;
    private CameraDevice camera;
    private CameraCaptureSession session;
    private ImageReader reader;
    private HandlerThread thread;
    private Handler handler;
    private volatile boolean done;

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(0xFF000000);
        preview = new TextureView(this);
        root.addView(preview, new FrameLayout.LayoutParams(-1, -1));
        TextView hint = new TextView(this);
        hint.setText(L.t("Наведите камеру на QR-код", "Point the camera at a QR code"));
        hint.setTextColor(0xFFE7E5E1);
        hint.setTextSize(16);
        hint.setGravity(Gravity.CENTER);
        hint.setPadding(0, 0, 0, 120);
        root.addView(hint, new FrameLayout.LayoutParams(-1, -2, Gravity.BOTTOM));
        setContentView(root);
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.CAMERA}, 1);
            return;
        }
        thread = new HandlerThread("hermes-scan");
        thread.start();
        handler = new Handler(thread.getLooper());
        if (preview.isAvailable()) open();
        else preview.setSurfaceTextureListener(new TextureView.SurfaceTextureListener() {
            public void onSurfaceTextureAvailable(SurfaceTexture s, int w, int h) {
                open();
            }

            public void onSurfaceTextureSizeChanged(SurfaceTexture s, int w, int h) {
            }

            public boolean onSurfaceTextureDestroyed(SurfaceTexture s) {
                return true;
            }

            public void onSurfaceTextureUpdated(SurfaceTexture s) {
            }
        });
    }

    @Override
    public void onRequestPermissionsResult(int req, String[] perms, int[] res) {
        if (res.length == 0 || res[0] != PackageManager.PERMISSION_GRANTED) {
            Toast.makeText(this, L.t("Нет доступа к камере", "No camera access"), Toast.LENGTH_SHORT).show();
            finish();
        }
        // onResume runs again and opens the camera
    }

    @Override
    protected void onPause() {
        close();
        super.onPause();
    }

    private void open() {
        try {
            CameraManager cm = getSystemService(CameraManager.class);
            String id = null;
            for (String c : cm.getCameraIdList()) {
                Integer facing = cm.getCameraCharacteristics(c).get(CameraCharacteristics.LENS_FACING);
                if (facing != null && facing == CameraCharacteristics.LENS_FACING_BACK) {
                    id = c;
                    break;
                }
            }
            if (id == null) id = cm.getCameraIdList()[0];
            StreamConfigurationMap map = cm.getCameraCharacteristics(id).get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP);
            Size size = pick(map.getOutputSizes(ImageFormat.YUV_420_888));
            reader = ImageReader.newInstance(size.getWidth(), size.getHeight(), ImageFormat.YUV_420_888, 2);
            reader.setOnImageAvailableListener(this::frame, handler);
            preview.getSurfaceTexture().setDefaultBufferSize(size.getWidth(), size.getHeight());
            cm.openCamera(id, new CameraDevice.StateCallback() {
                @Override
                public void onOpened(CameraDevice c) {
                    camera = c;
                    startSession(size);
                }

                @Override
                public void onDisconnected(CameraDevice c) {
                    c.close();
                }

                @Override
                public void onError(CameraDevice c, int error) {
                    c.close();
                    fail(L.t("Камера недоступна", "The camera is unavailable"));
                }
            }, handler);
        } catch (Exception e) {
            fail(e.getMessage());
        }
    }

    /** About 1280x720: enough for a code, cheap to decode. */
    private static Size pick(Size[] sizes) {
        Size best = sizes[0];
        for (Size s : sizes) {
            long d = Math.abs((long) s.getWidth() * s.getHeight() - 1280L * 720);
            long bd = Math.abs((long) best.getWidth() * best.getHeight() - 1280L * 720);
            if (d < bd) best = s;
        }
        return best;
    }

    private void startSession(Size size) {
        try {
            Surface view = new Surface(preview.getSurfaceTexture());
            CaptureRequest.Builder b = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW);
            b.addTarget(view);
            b.addTarget(reader.getSurface());
            b.set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE);
            camera.createCaptureSession(Arrays.asList(view, reader.getSurface()), new CameraCaptureSession.StateCallback() {
                @Override
                public void onConfigured(CameraCaptureSession s) {
                    session = s;
                    try {
                        s.setRepeatingRequest(b.build(), null, handler);
                    } catch (Exception e) {
                        fail(e.getMessage());
                    }
                }

                @Override
                public void onConfigureFailed(CameraCaptureSession s) {
                    fail(L.t("Камера недоступна", "The camera is unavailable"));
                }
            }, handler);
        } catch (Exception e) {
            fail(e.getMessage());
        }
    }

    private byte[] gray;

    private void frame(ImageReader r) {
        Image img = r.acquireLatestImage();
        if (img == null) return;
        try {
            if (done) return;
            int w = img.getWidth(), h = img.getHeight();
            Image.Plane y = img.getPlanes()[0];
            ByteBuffer buf = y.getBuffer();
            int stride = y.getRowStride();
            if (gray == null || gray.length != w * h) gray = new byte[w * h];
            for (int row = 0; row < h; row++) {
                buf.position(row * stride);
                buf.get(gray, row * w, w);
            }
            String text = Mobile.decodeQR(gray, w, h);
            if (text != null && !text.isEmpty()) {
                done = true;
                runOnUiThread(() -> {
                    setResult(RESULT_OK, new Intent().putExtra("text", text));
                    finish();
                });
            }
        } catch (Exception ignored) {
        } finally {
            img.close();
        }
    }

    private void fail(String msg) {
        runOnUiThread(() -> {
            Toast.makeText(this, msg, Toast.LENGTH_SHORT).show();
            finish();
        });
    }

    private void close() {
        try {
            if (session != null) session.close();
            if (camera != null) camera.close();
            if (reader != null) reader.close();
        } catch (Exception ignored) {
        }
        session = null;
        camera = null;
        reader = null;
        if (thread != null) {
            thread.quitSafely();
            thread = null;
        }
    }
}
